package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestGenerateAndPackage(t *testing.T) {
	dir := t.TempDir()
	ecs := filepath.Join(dir, "ecs.yml")
	apm := filepath.Join(dir, "apm")
	registry := filepath.Join(dir, "registry")
	if err := os.MkdirAll(apm, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(ecs, `
host.ip:
  type: ip
  short: Host addresses.
  normalize: [array]
span.id:
  type: keyword
  short: The ECS span ID.
`)
	write(filepath.Join(apm, "document.go"), `package modeljson
type Document struct {
 Span *Span `+"`json:\"span,omitempty\"`"+`
 Transaction *Transaction `+"`json:\"transaction,omitempty\"`"+`
}
type Span struct {
 ID string `+"`json:\"id,omitempty\"`"+`
 Name string `+"`json:\"name,omitempty\"`"+`
 Type string `+"`json:\"type,omitempty\"`"+`
 Links []Link `+"`json:\"links,omitempty\"`"+`
}
type Transaction struct { Name string `+"`json:\"name,omitempty\"`"+` }
type Link struct { ID string `+"`json:\"id,omitempty\"`"+` }
`)
	out := filepath.Join(registry, "elastic.yaml")
	const schemaURL = "https://github.com/o/r/releases/download/9.6.0+apm1.23.0/resolved.yaml"
	if err := run(ecs, apm, out, "9.6.0", "1.23.0", "https://github.com/o/r/releases/download", "/resolved.yaml"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var result definition
	if err := yaml.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if result.FileFormat != "definition/2" {
		t.Fatalf("unexpected format %q", result.FileFormat)
	}
	fields := map[string]attribute{}
	for _, field := range result.Attributes {
		fields[field.Key] = field
	}
	for key, typ := range map[string]string{
		"host.ip": "string[]", "span.id": "string", "span.name": "string",
		"span.type": "string", "transaction.name": "string", "span.links": "any",
	} {
		if got := fields[key].Type; got != typ {
			t.Errorf("%s type = %q, want %q", key, got, typ)
		}
	}
	if fields["span.id"].Brief != "The ECS span ID." || fields["span.id"].Annotations["elastic.apm.type"] != "string" {
		t.Errorf("ECS did not take precedence: %+v", fields["span.id"])
	}
	if err := run(ecs, apm, out, "9.6.0", "1.23.0", "https://github.com/o/r/releases/download", "/resolved.yaml"); err != nil {
		t.Fatal(err)
	}
	repeated, err := os.ReadFile(out)
	if err != nil || string(data) != string(repeated) {
		t.Fatalf("generation not deterministic: %v", err)
	}

	manifestData, err := os.ReadFile(filepath.Join(registry, "manifest.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest manifest
	if err := yaml.Unmarshal(manifestData, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.SchemaURL != schemaURL {
		t.Fatalf("definition schema URL = %q, want %q", manifest.SchemaURL, schemaURL)
	}
	weaver, err := exec.LookPath("weaver")
	if err != nil {
		t.Skip("Weaver not installed")
	}
	pkg := filepath.Join(dir, "package")
	for _, args := range [][]string{
		{"registry", "check", "--v2", "-r", registry},
		{"registry", "package", "--v2", "-r", registry, "-o", pkg, "--resolved-registry-uri", "resolved.yaml"},
		{"registry", "check", "--v2", "-r", pkg},
	} {
		output, err := exec.Command(weaver, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("weaver %v: %v\n%s", args, err, output)
		}
	}
	resolved, err := os.ReadFile(filepath.Join(pkg, "resolved.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		FileFormat string      `yaml:"file_format"`
		SchemaURL  string      `yaml:"schema_url"`
		Catalog    []attribute `yaml:"attribute_catalog"`
	}
	if err := yaml.Unmarshal(resolved, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.FileFormat != "resolved/2.0" {
		t.Fatalf("unexpected resolved format %q", parsed.FileFormat)
	}
	if parsed.SchemaURL != schemaURL {
		t.Fatalf("resolved schema URL = %q, want %q", parsed.SchemaURL, schemaURL)
	}
	packageManifest, err := os.ReadFile(filepath.Join(pkg, "manifest.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(packageManifest, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.SchemaURL != schemaURL {
		t.Fatalf("package schema URL = %q, want %q", manifest.SchemaURL, schemaURL)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download/manifest.yaml":
			http.Redirect(w, r, "/cdn/manifest.yaml", http.StatusFound)
		case "/cdn/manifest.yaml":
			http.ServeFile(w, r, filepath.Join(pkg, "manifest.yaml"))
		case "/download/resolved.yaml":
			http.ServeFile(w, r, filepath.Join(pkg, "resolved.yaml"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	output, err := exec.Command(weaver, "registry", "check", "--v2", "-r", server.URL+"/download/manifest.yaml").CombinedOutput()
	if err != nil {
		t.Fatalf("failed to load redirected published manifest: %v\n%s", err, output)
	}
	found := false
	for _, attr := range parsed.Catalog {
		found = found || attr.Key == "transaction.name"
	}
	if !found {
		t.Fatal("transaction.name missing from resolved catalog")
	}
	consumer := filepath.Join(dir, "consumer")
	if err := os.MkdirAll(consumer, 0755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(consumer, "manifest.yaml"), fmt.Sprintf("file_format: definition_manifest/2.0\nschema_url: https://example.invalid/consumer/0.1.0\ndependencies:\n  - schema_url: %s\n    registry_path: %q\n", schemaURL, pkg))
	write(filepath.Join(consumer, "consumer.yaml"), `file_format: definition/2
spans:
  - type: consumer.span
    name:
      note: Test span.
    kind: internal
    brief: Test span.
    stability: development
    attributes:
      - ref: transaction.name
`)
	output, err = exec.Command(weaver, "registry", "check", "--v2", "-r", consumer).CombinedOutput()
	if err != nil {
		t.Fatalf("consumer failed to reference packaged APM field: %v\n%s", err, output)
	}
}

func TestRegistryVersionValidation(t *testing.T) {
	for _, tc := range []struct {
		ecs, apm, base string
	}{
		{"v9.6.0", "1.23.0", "https://example.invalid"},
		{"9.6.0", "1.23.0-beta", "https://example.invalid"},
		{"09.6.0", "1.23.0", "https://example.invalid"},
		{"9.6.0", "1.23.0", "https://example.invalid/schema?x=y"},
		{"9.6.0", "1.23.0", "/relative"},
	} {
		if _, err := registryManifest(tc.ecs, tc.apm, tc.base, ""); err == nil {
			t.Errorf("accepted invalid versions or base: %+v", tc)
		}
	}
	m, err := registryManifest("9.6.0", "1.23.0", "https://example.invalid/schema/", "")
	if err != nil || m.SchemaURL != "https://example.invalid/schema/9.6.0+apm1.23.0" {
		t.Fatalf("unexpected manifest: %+v, %v", m, err)
	}
	m, err = registryManifest("9.6.0", "1.23.0", "https://github.com/o/r/releases/download", "/resolved.yaml")
	if err != nil || m.SchemaURL != "https://github.com/o/r/releases/download/9.6.0+apm1.23.0/resolved.yaml" {
		t.Fatalf("unexpected release asset URL: %+v, %v", m, err)
	}
	if _, err := registryManifest("9.6.0", "1.23.0", "https://example.invalid", "/resolved.yaml?bad=1"); err == nil {
		t.Fatal("accepted invalid suffix")
	}
}

func TestInvalidInput(t *testing.T) {
	if _, err := readECS([]byte("field:\n  type: new_type\n  short: Field.\n")); err == nil || !strings.Contains(err.Error(), "new_type") {
		t.Fatalf("expected unknown type error, got %v", err)
	}
	if _, err := readECS([]byte("{}")); err == nil {
		t.Fatal("empty ECS input was accepted")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "model.go"), []byte("package modeljson\ntype Document struct { Field Unknown `json:\"field\"` }\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := readAPM(dir); err == nil || !strings.Contains(err.Error(), "unknown type") {
		t.Fatalf("expected unknown APM type error, got %v", err)
	}
}
