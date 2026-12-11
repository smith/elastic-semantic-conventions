package main

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestECSFieldSetsRequireCoverage(t *testing.T) {
	fields := map[string]attribute{"agent.type": {Key: "agent.type"}}
	for _, input := range []string{
		"{}",
		"agent:\n  short: Agent fields.\n  fields:\n    agent.id: {}\n",
	} {
		if _, err := readECSFieldSets([]byte(input), fields); err == nil {
			t.Errorf("expected error for incomplete field sets: %s", input)
		}
	}
}

func TestGenerateAndPackage(t *testing.T) {
	dir := t.TempDir()
	ecs := filepath.Join(dir, "ecs.yml")
	ecsFieldSets := filepath.Join(dir, "ecs-nested.yml")
	apm := filepath.Join(dir, "apm")
	apmSpec := filepath.Join(dir, "apm-spec")
	registry := filepath.Join(dir, "registry")
	otel := filepath.Join(dir, "otel")
	if err := os.MkdirAll(apm, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(otel, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(apmSpec, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(otel, "manifest.yaml"), "file_format: definition_manifest/2.0\nschema_url: https://opentelemetry.io/schemas/1.45.0\n")
	write(filepath.Join(apmSpec, "span.json"), `{"properties":{"id":{"description":"A span ID."},"name":{"description":"A span name."},"type":{"description":"A span type."},"subtype":{"description":"A span subtype."},"context":{"properties":{"db":{"properties":{"statement":{"description":"A database statement."}}},"message":{"properties":{"body":{"description":"A message body."}}},"destination":{"properties":{"service":{"properties":{}}}}}}}}`)
	write(filepath.Join(apmSpec, "transaction.json"), `{"properties":{"name":{"description":"A transaction name."},"type":{"description":"A transaction type."},"span_count":{"properties":{"started":{"description":"Started spans."}}},"context":{"properties":{"message":{"properties":{}}}}}}`)
	write(filepath.Join(apmSpec, "error.json"), `{"properties":{"culprit":{"description":"The culprit."}}}`)
	write(filepath.Join(apmSpec, "metadata.json"), `{"properties":{"cloud":{"properties":{}},"network":{"properties":{}},"process":{"properties":{}},"user":{"properties":{}},"service":{"properties":{"agent":{"properties":{}},"name":{"description":"A service name."}}}}}`)
	write(filepath.Join(apmSpec, "metricset.json"), `{"properties":{"span":{"properties":{}},"transaction":{"properties":{"name":{"description":"A correlated transaction."}}}}}`)
	write(filepath.Join(otel, "otel.yaml"), `file_format: definition/2
attributes:
  - key: otel.example
    type: string
    brief: Example.
    stability: stable
  - key: span.id
    type: int
    brief: An intentionally conflicting OTel field.
    stability: development
attribute_groups:
  - id: client
    visibility: public
    brief: OpenTelemetry client group.
    stability: development
    attributes:
      - ref: otel.example
spans:
  - type: otel.example
    kind: internal
    name:
      note: Example.
    brief: Example.
    stability: development
    attributes:
      - ref: span.id
entities:
  - type: example.entity
    brief: An example entity.
    stability: development
    identity:
      - ref: otel.example
    description:
      - ref: span.id
`)
	write(ecs, `
"@timestamp":
  type: date
  short: Timestamp.
_doc_count:
  type: long
  short: Document count.
host.ip:
  type: ip
  short: Host addresses.
  normalize: [array]
  otel:
    - relation: match
      attribute: host.ip
      stability: stable
    - relation: equivalent
      attribute: network.address
      note: Equivalent example.
    - relation: related
      attribute: server.address
    - relation: conflict
      attribute: host.ip
    - relation: metric
      metric: system.example
    - relation: otlp
      otlp_field: time_unix_nano
    - relation: na
client.geo.name:
  type: keyword
  short: Client location.
span.id:
  type: keyword
  short: The ECS span ID.
`)
	write(ecsFieldSets, `
base:
  short: Root fields.
  fields:
    "@timestamp": {}
    _doc_count: {}
host:
  short: Host fields.
  description: Fields describing a host.
  fields:
    host.ip: {}
    nonexported.field: {}
client:
  short: Client fields.
  fields:
    client.geo.name: {}
geo:
  short: Geographic fields.
  prefix: "geo."
  reusable:
    expected:
      - full: client.geo
  fields:
    geo.name: {}
span:
  short: Span fields.
  fields:
    span.id: {}
    host.ip: {}
`)
	write(filepath.Join(apm, "document.go"), `package modeljson
type Document struct {
 Timestamp string `+"`json:\"@timestamp,omitempty\"`"+`
 DocCount int `+"`json:\"_doc_count,omitempty\"`"+`
 Span *Span `+"`json:\"span,omitempty\"`"+`
 Transaction *Transaction `+"`json:\"transaction,omitempty\"`"+`
 Error *Error `+"`json:\"error,omitempty\"`"+`
 Service *Service `+"`json:\"service,omitempty\"`"+`
}
type Span struct {
 ID int `+"`json:\"id,omitempty\"`"+`
 Name string `+"`json:\"name,omitempty\"`"+`
 Type string `+"`json:\"type,omitempty\"`"+`
 Subtype string `+"`json:\"subtype,omitempty\"`"+`
 DB *DB `+"`json:\"db,omitempty\"`"+`
 Message *Message `+"`json:\"message,omitempty\"`"+`
 Links []Link `+"`json:\"links,omitempty\"`"+`
}
type Transaction struct { Name string `+"`json:\"name,omitempty\"`"+`; Type string `+"`json:\"type,omitempty\"`"+`; SpanCount *SpanCount `+"`json:\"span_count,omitempty\"`"+` }
type SpanCount struct { Started int `+"`json:\"started,omitempty\"`"+` }
type DB struct { Statement string `+"`json:\"statement,omitempty\"`"+` }
type Message struct { Body string `+"`json:\"body,omitempty\"`"+` }
type Service struct { Name string `+"`json:\"name,omitempty\"`"+` }
type Error struct { Culprit string `+"`json:\"culprit,omitempty\"`"+` }
type Link struct { ID string `+"`json:\"id,omitempty\"`"+` }
`)
	out := filepath.Join(registry, "elastic.yaml")
	const schemaURL = "https://github.com/o/r/schemas/0.1.0"
	if err := run(ecs, apm, apmSpec, out, "0.1.0", "9.6.0", "1.23.0", "1.44.0", "1.45.0", otel, "https://github.com/o/r/schemas"); err != nil {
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
	for _, excluded := range []string{"@timestamp", "_doc_count"} {
		if _, ok := fields[excluded]; ok {
			t.Errorf("excluded document field %q generated", excluded)
		}
	}
	for key, typ := range map[string]string{
		"host.ip": "string[]", "span.id": "string", "span.name": "string",
		"span.type": "string", "transaction.name": "string", "span.links": "any",
	} {
		if got := fields[key].Type; got != typ {
			t.Errorf("%s type = %q, want %q", key, got, typ)
		}
	}
	if fields["span.id"].Brief != "A span ID." || fields["span.id"].Annotations["elastic.ecs.brief"] != "The ECS span ID." || fields["span.id"].Annotations["elastic.apm.type"] != "int" {
		t.Errorf("ECS metadata or APM description missing: %+v", fields["span.id"])
	}
	for key, brief := range map[string]string{
		"transaction.name": "A transaction name.", "span.name": "A span name.",
		"transaction.type": "A transaction type.", "span.type": "A span type.",
		"span.subtype": "A span subtype.", "span.db.statement": "A database statement.",
		"span.message.body": "A message body.", "service.name": "A service name.",
		"transaction.span_count.started": "Started spans.", "error.culprit": "The culprit.",
	} {
		if fields[key].Brief != brief {
			t.Errorf("%s brief = %q, want %q", key, fields[key].Brief, brief)
		}
	}
	if fields["span.links"].Brief != "Elastic APM document field span.links." {
		t.Fatal("field without an intake description should retain its placeholder")
	}
	if fields["transaction.name"].Annotations["elastic.apm.description_source"] != "https://github.com/elastic/apm-data/blob/v1.23.0/input/elasticapm/docs/spec/v2/transaction.json#/properties/name" {
		t.Fatal("APM description provenance missing")
	}
	mappings, ok := fields["host.ip"].Annotations["elastic.ecs.otel"].([]any)
	if !ok || len(mappings) != 7 {
		t.Fatalf("ECS OTel mappings not preserved: %#v", fields["host.ip"].Annotations)
	}
	for i, relation := range []string{"match", "equivalent", "related", "conflict", "metric", "otlp", "na"} {
		if mapping, ok := mappings[i].(map[string]any); !ok || mapping["relation"] != relation {
			t.Errorf("mapping %d = %#v, want relation %q", i, mappings[i], relation)
		}
	}
	if err := run(ecs, apm, apmSpec, out, "0.1.0", "9.6.0", "1.23.0", "1.44.0", "1.45.0", otel, "https://github.com/o/r/schemas"); err != nil {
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
	if len(manifest.Dependencies) != 1 || manifest.Dependencies[0].SchemaURL != "https://opentelemetry.io/schemas/1.45.0" || !strings.Contains(manifest.Description, "ECS OTel alignment: 1.44.0") {
		t.Fatalf("incorrect OTel dependency or provenance: %+v", manifest)
	}
	weaver, err := exec.LookPath("weaver")
	if err != nil {
		t.Skip("Weaver not installed")
	}
	otelPackage := filepath.Join(dir, "otel-package")
	output, err := exec.Command(weaver, "registry", "package", "--v2", "-r", otel, "-o", otelPackage, "--resolved-registry-uri", "resolved.yaml").CombinedOutput()
	if err != nil {
		t.Fatalf("package OTel fixture: %v\n%s", err, output)
	}
	config := filepath.Join(dir, "weaver.toml")
	write(config, fmt.Sprintf("[resolve.schema_url_overrides]\n\"https://opentelemetry.io/schemas/1.45.0\" = %q\n", otelPackage))
	split := filepath.Join(dir, "registries")
	if err := generateRegistries(ecs, ecsFieldSets, apm, apmSpec, filepath.Join(otelPackage, "resolved.yaml"), split, "0.1.0", "9.6.0", "1.23.0", "1.44.0", "1.45.0", otel, "https://github.com/o/r/schemas"); err != nil {
		t.Fatal(err)
	}
	ecsDefinition, err := os.ReadFile(filepath.Join(split, "ecs", "ecs.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var ecsRegistry definition
	if err := yaml.Unmarshal(ecsDefinition, &ecsRegistry); err != nil {
		t.Fatal(err)
	}
	if len(ecsRegistry.AttributeGroups) != 4 ||
		ecsRegistry.AttributeGroups[0].ID != "client" ||
		ecsRegistry.AttributeGroups[1].ID != "geo" ||
		!reflect.DeepEqual(ecsRegistry.AttributeGroups[1].Attributes, []attributeRef{{Ref: "client.geo.name"}}) ||
		ecsRegistry.AttributeGroups[2].ID != "host" ||
		ecsRegistry.AttributeGroups[2].Note != "Fields describing a host." ||
		!reflect.DeepEqual(ecsRegistry.AttributeGroups[2].Attributes, []attributeRef{{Ref: "host.ip"}}) ||
		ecsRegistry.AttributeGroups[3].ID != "span" ||
		!reflect.DeepEqual(ecsRegistry.AttributeGroups[3].Attributes, []attributeRef{{Ref: "host.ip"}, {Ref: "span.id"}}) {
		t.Fatalf("unexpected ECS field-set groups: %+v", ecsRegistry.AttributeGroups)
	}
	for _, name := range []string{"ecs", "apm", "otel-export"} {
		pkgPath := filepath.Join(dir, name+"-package")
		output, err = exec.Command(weaver, "registry", "package", "--v2", "--config", config, "-r", filepath.Join(split, name), "-o", pkgPath, "--resolved-registry-uri", "resolved.yaml").CombinedOutput()
		if err != nil {
			t.Fatalf("package %s: %v\n%s", name, err, output)
		}
		f, err := os.OpenFile(config, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(f, "%q = %q\n", "https://github.com/o/r/schemas/"+name+"/0.1.0", pkgPath); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	splitPackage := filepath.Join(dir, "split-package")
	output, err = exec.Command(weaver, "registry", "package", "--v2", "--config", config, "-r", filepath.Join(split, "combined"), "-o", splitPackage, "--resolved-registry-uri", "resolved.yaml").CombinedOutput()
	if err != nil {
		t.Fatalf("package combined registry: %v\n%s", err, output)
	}
	output, err = exec.Command(weaver, "registry", "check", "--v2", "--config", config, "-r", splitPackage).CombinedOutput()
	if err != nil {
		t.Fatalf("load combined package: %v\n%s", err, output)
	}
	splitData, err := os.ReadFile(filepath.Join(splitPackage, "resolved.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var combined struct {
		Dependencies []string    `yaml:"dependencies"`
		Catalog      []attribute `yaml:"attribute_catalog"`
		Registry     struct {
			AttributeGroups []struct {
				ID    string `yaml:"id"`
				Brief string `yaml:"brief"`
			} `yaml:"attribute_groups"`
			Spans    []any `yaml:"spans"`
			Entities []any `yaml:"entities"`
		} `yaml:"registry"`
	}
	if err := yaml.Unmarshal(splitData, &combined); err != nil {
		t.Fatal(err)
	}
	if len(combined.Dependencies) != 4 || len(combined.Registry.AttributeGroups) != 6 {
		t.Fatalf("combined registry missing source dependencies or groups: %+v", combined)
	}
	foundClient := false
	for _, group := range combined.Registry.AttributeGroups {
		if group.ID == "client" && group.Brief == "Client fields." {
			foundClient = true
		}
	}
	if !foundClient {
		t.Fatal("combined registry missing ECS client field set or imported conflicting OpenTelemetry group")
	}
	if len(combined.Registry.Spans) != 1 || len(combined.Registry.Entities) != 1 {
		t.Fatal("combined registry missing OpenTelemetry signals")
	}
	sourceTypes := map[string]bool{}
	otelPresent := false
	for _, field := range combined.Catalog {
		if field.Key == "@timestamp" || field.Key == "_doc_count" {
			t.Errorf("excluded document field %q in combined registry", field.Key)
		}
		if field.Key == "span.id" {
			sourceTypes[field.Type] = true
		}
		otelPresent = otelPresent || field.Key == "otel.example"
	}
	if !sourceTypes["string"] || !sourceTypes["int"] {
		t.Fatalf("combined registry lost conflicting source definitions: %v", sourceTypes)
	}
	if !otelPresent {
		t.Fatal("combined registry missing otherwise unreferenced OTel attribute")
	}
	publishedPackages := map[string]string{
		"ecs": filepath.Join(dir, "ecs-package"), "apm": filepath.Join(dir, "apm-package"),
		"otel-export": filepath.Join(dir, "otel-export-package"), "otel": otelPackage, "combined": splitPackage,
	}
	publication := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for name, directory := range publishedPackages {
			switch r.URL.Path {
			case "/schemas/" + name + "/0.1.0":
				data, err := os.ReadFile(filepath.Join(directory, "manifest.yaml"))
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				text := strings.Replace(string(data), "resolved_registry_uri: resolved.yaml", "resolved_registry_uri: http://"+r.Host+"/download/"+name+"-resolved.yaml", 1)
				fmt.Fprint(w, strings.ReplaceAll(text, "https://github.com/o/r/schemas", "http://"+r.Host+"/schemas"))
				return
			case "/download/" + name + "-manifest.yaml":
				data, err := os.ReadFile(filepath.Join(directory, "manifest.yaml"))
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				text := strings.Replace(string(data), "resolved_registry_uri: resolved.yaml", "resolved_registry_uri: "+name+"-resolved.yaml", 1)
				fmt.Fprint(w, strings.ReplaceAll(text, "https://github.com/o/r/schemas", "http://"+r.Host+"/schemas"))
				return
			case "/download/" + name + "-resolved.yaml":
				data, err := os.ReadFile(filepath.Join(directory, "resolved.yaml"))
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				fmt.Fprint(w, strings.ReplaceAll(string(data), "https://github.com/o/r/schemas", "http://"+r.Host+"/schemas"))
				return
			}
		}
		http.NotFound(w, r)
	}))
	defer publication.Close()
	output, err = exec.Command(weaver, "registry", "check", "--v2", "-r", publication.URL+"/schemas/apm/0.1.0").CombinedOutput()
	if err != nil {
		t.Fatalf("extensionless schema URL: %v\n%s", err, output)
	}
	remoteConfig := filepath.Join(dir, "remote.toml")
	write(remoteConfig, fmt.Sprintf(`[resolve.schema_url_overrides]
"https://opentelemetry.io/schemas/1.45.0" = %q
%q = %q
%q = %q
%q = %q
`, publication.URL+"/download/otel-manifest.yaml",
		publication.URL+"/schemas/ecs/0.1.0", publication.URL+"/download/ecs-manifest.yaml",
		publication.URL+"/schemas/apm/0.1.0", publication.URL+"/download/apm-manifest.yaml",
		publication.URL+"/schemas/otel-export/0.1.0", publication.URL+"/download/otel-export-manifest.yaml"))
	output, err = exec.Command(weaver, "registry", "check", "--v2", "--config", remoteConfig, "-r", publication.URL+"/schemas/combined/0.1.0").CombinedOutput()
	if err != nil {
		t.Fatalf("load combined package through schema URL with dependency overrides: %v\n%s", err, output)
	}
	write(remoteConfig, fmt.Sprintf(`[resolve.schema_url_overrides]
"https://opentelemetry.io/schemas/1.45.0" = %q
%q = %q
%q = %q
%q = %q
`, publication.URL+"/download/otel-manifest.yaml",
		publication.URL+"/schemas/ecs/0.1.0", publication.URL+"/download/ecs-manifest.yaml",
		publication.URL+"/schemas/apm/0.1.0", publication.URL+"/download/apm-manifest.yaml",
		publication.URL+"/schemas/otel-export/0.1.0", publication.URL+"/download/otel-export-manifest.yaml"))
	output, err = exec.Command(weaver, "registry", "check", "--v2", "--config", remoteConfig, "-r", publication.URL+"/download/combined-manifest.yaml").CombinedOutput()
	if err != nil {
		t.Fatalf("load published combined package: %v\n%s", err, output)
	}
	docs := filepath.Join(dir, "docs")
	apmManifest := filepath.Join(dir, "apm-package", "manifest.yaml")
	apmManifestData, err := os.ReadFile(apmManifest)
	if err != nil {
		t.Fatal(err)
	}
	oldDescription := "Fields from the Elastic APM data 1.23.0 Elasticsearch document model."
	if !strings.Contains(string(apmManifestData), oldDescription) {
		t.Fatal("APM publication manifest is missing its description")
	}
	write(apmManifest, strings.Replace(string(apmManifestData), oldDescription, "Custom registry description & context.", 1))
	paramsFile := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		params := filepath.Join(dir, "params.yaml")
		write(params, "params:\n  "+strings.ReplaceAll(string(data), "\n", "\n  ")+"\n")
		return params
	}
	output, err = exec.Command(weaver, "registry", "generate", "--v2", "-r", filepath.Join(dir, "apm-package"), "-t", "templates/registry", "--params", paramsFile(apmManifest), "-D", "registry=apm", "-D", "version=0.1.0", "html", docs).CombinedOutput()
	if err != nil {
		t.Fatalf("generate Weaver documentation: %v\n%s", err, output)
	}
	docHTML, err := os.ReadFile(filepath.Join(docs, "index.html"))
	if err != nil || !strings.Contains(string(docHTML), "transaction.name") || !strings.Contains(string(docHTML), "A transaction name.") ||
		!strings.Contains(string(docHTML), "<h1>Elastic APM</h1>") || !strings.Contains(string(docHTML), `href="../ecs/"`) ||
		!strings.Contains(string(docHTML), `id="field-search"`) || !strings.Contains(string(docHTML), `id="field-apm-data-transaction.name"`) ||
		!strings.Contains(string(docHTML), `src="https://raw.githubusercontent.com/elastic/eui/`) ||
		!strings.Contains(string(docHTML), "Custom registry description &amp; context.") ||
		!strings.Contains(html.UnescapeString(string(docHTML)), `href="https://github.com/elastic/apm-data/blob/v1.23.0/input/elasticapm/docs/spec/v2/transaction.json"`) ||
		!strings.Contains(html.UnescapeString(string(docHTML)), `#/properties/name</span>`) {
		t.Fatalf("generated documentation missing APM field: %v", err)
	}
	assertExternalLinks(t, docHTML)
	output, err = exec.Command(weaver, "registry", "generate", "--v2", "-r", filepath.Join(split, "combined"), "-t", "templates/registry", "--params", paramsFile(filepath.Join(split, "combined", "manifest.yaml")), "html", docs).CombinedOutput()
	if err != nil {
		t.Fatalf("generate combined documentation: %v\n%s", err, output)
	}
	docHTML, err = os.ReadFile(filepath.Join(docs, "index.html"))
	if err != nil || !strings.Contains(string(docHTML), "<code>transaction.name</code>") {
		t.Fatalf("combined documentation missing imported APM field: %v", err)
	}
	if count := strings.Count(string(docHTML), `id="field-ecs-client.geo.name"`); count != 1 {
		t.Fatalf("reused ECS field appears %d times in combined attribute table, want 1", count)
	}
	decodedHTML := html.UnescapeString(string(docHTML))
	for _, want := range []string{
		`class="property-table"`, `class="attribute-detail-table"`, "<code>example.entity</code>",
		"An example entity.", "An intentionally conflicting OTel field.", "Equivalent example.", "time_unix_nano",
		"Fields from ECS 9.6.0 and Elastic APM data 1.23.0",
		"https://opentelemetry.io/docs/specs/otel/entities/", "https://opentelemetry.io/docs/specs/semconv/general/events/",
		"https://opentelemetry.io/docs/specs/semconv/general/trace/", "https://opentelemetry.io/docs/specs/semconv/general/metrics/",
		"https://opentelemetry.io/docs/concepts/signals/traces/#attributes", "https://opentelemetry.io/docs/specs/semconv/how-to-write-conventions/#defining-attributes",
	} {
		if !strings.Contains(decodedHTML, want) {
			t.Errorf("combined documentation missing %q", want)
		}
	}
	if strings.Contains(string(docHTML), "<pre") {
		t.Error("documentation contains a raw JSON block")
	}
	assertExternalLinks(t, docHTML)
	pkg := filepath.Join(dir, "package")
	for _, args := range [][]string{
		{"registry", "check", "--v2", "--config", config, "-r", registry},
		{"registry", "package", "--v2", "--include-unreferenced", "--config", config, "-r", registry, "-o", pkg, "--resolved-registry-uri", "resolved.yaml"},
		{"registry", "check", "--v2", "--config", config, "-r", pkg},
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
	otelManifest, err := os.ReadFile(filepath.Join(otelPackage, "manifest.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	publishedOTelManifest := strings.Replace(string(otelManifest), "resolved_registry_uri: resolved.yaml", "resolved_registry_uri: otel-resolved.yaml", 1)
	if publishedOTelManifest == string(otelManifest) {
		t.Fatal("OTel publication manifest has unexpected resolved URI")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download/manifest.yaml":
			http.Redirect(w, r, "/cdn/manifest.yaml", http.StatusFound)
		case "/cdn/manifest.yaml":
			http.ServeFile(w, r, filepath.Join(pkg, "manifest.yaml"))
		case "/download/resolved.yaml":
			http.ServeFile(w, r, filepath.Join(pkg, "resolved.yaml"))
		case "/download/otel-manifest.yaml":
			fmt.Fprint(w, publishedOTelManifest)
		case "/download/otel-resolved.yaml":
			http.ServeFile(w, r, filepath.Join(otelPackage, "resolved.yaml"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	write(config, fmt.Sprintf("[resolve.schema_url_overrides]\n\"https://opentelemetry.io/schemas/1.45.0\" = %q\n", server.URL+"/download/otel-manifest.yaml"))
	output, err = exec.Command(weaver, "registry", "check", "--v2", "--config", config, "-r", server.URL+"/download/manifest.yaml").CombinedOutput()
	if err != nil {
		t.Fatalf("failed to load redirected published manifest: %v\n%s", err, output)
	}
	found := false
	foundMappings := false
	spanIDTypes := map[string]bool{}
	for _, attr := range parsed.Catalog {
		found = found || (attr.Key == "transaction.name" && attr.Brief == "A transaction name.")
		if attr.Key == "host.ip" {
			foundMappings = reflect.DeepEqual(attr.Annotations["elastic.ecs.otel"], fields["host.ip"].Annotations["elastic.ecs.otel"])
		}
		if attr.Key == "span.id" {
			spanIDTypes[attr.Type] = true
		}
	}
	if !found {
		t.Fatal("transaction.name missing from resolved catalog")
	}
	if !foundMappings {
		t.Fatal("ECS OTel mappings missing or changed in resolved catalog")
	}
	if !spanIDTypes["string"] || !spanIDTypes["int"] {
		t.Fatalf("conflicting ECS and OTel definitions were not preserved: %v", spanIDTypes)
	}
	consumer := filepath.Join(dir, "consumer")
	if err := os.MkdirAll(consumer, 0755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(consumer, "manifest.yaml"), fmt.Sprintf("file_format: definition_manifest/2.0\nschema_url: https://example.invalid/consumer/0.1.0\ndependencies:\n  - schema_url: %s\n    registry_path: %q\n  - schema_url: https://opentelemetry.io/schemas/1.45.0\n    registry_path: %q\n", schemaURL, pkg, otelPackage))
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
      - ref: otel.example
`)
	output, err = exec.Command(weaver, "registry", "check", "--v2", "--config", config, "-r", consumer).CombinedOutput()
	if err != nil {
		t.Fatalf("consumer failed to reference packaged APM field: %v\n%s", err, output)
	}
}

func assertExternalLinks(t *testing.T, data []byte) {
	t.Helper()
	links := regexp.MustCompile(`(?s)<a href="https?://[^"]+"[^>]*>.*?</a>`).FindAllString(html.UnescapeString(string(data)), -1)
	if len(links) < 7 {
		t.Fatalf("expected OpenTelemetry and APM source links, got %d", len(links))
	}
	for _, link := range links {
		for _, required := range []string{`target="_blank"`, `rel="external noopener noreferrer"`, `class="external-icon"`, `class="visually-hidden"`} {
			if !strings.Contains(link, required) {
				t.Errorf("external link missing %s: %s", required, link)
			}
		}
	}
}

func TestAPMDescriptionSourceVersion(t *testing.T) {
	fields := map[string]attribute{
		"transaction.name": {Annotations: map[string]any{}},
	}
	schema := intakeProperty{Properties: map[string]intakeProperty{
		"name": {Description: "Transaction name."},
	}}
	applyAPMDescriptions(fields, schema, "transaction", "transaction.json", "", "2.4.6")
	want := "https://github.com/elastic/apm-data/blob/v2.4.6/input/elasticapm/docs/spec/v2/transaction.json#/properties/name"
	if got := fields["transaction.name"].Annotations["elastic.apm.description_source"]; got != want {
		t.Fatalf("description source = %v, want %s", got, want)
	}
}

func TestInvalidAPMSchema(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transaction.json")
	if err := os.WriteFile(path, []byte(`{}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := addAPMDescriptions(map[string]attribute{}, dir, "1.23.0"); err == nil || !strings.Contains(err.Error(), "no properties") {
		t.Fatalf("expected malformed schema error, got %v", err)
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
		if _, err := registryManifest("0.1.0", tc.ecs, tc.apm, "1.44.0", "1.45.0", "otel", tc.base); err == nil {
			t.Errorf("accepted invalid versions or base: %+v", tc)
		}
	}
	m, err := registryManifest("0.1.0", "9.6.0", "1.23.0", "1.44.0", "1.45.0", "otel", "https://example.invalid/schema/")
	if err != nil || m.SchemaURL != "https://example.invalid/schema/0.1.0" {
		t.Fatalf("unexpected manifest: %+v, %v", m, err)
	}
	if _, err := registryManifest("0.1.0", "9.6.0", "1.23.0", "1.44.0", "v1.45.0", "otel", "https://example.invalid"); err == nil {
		t.Fatal("accepted invalid OTel version")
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
