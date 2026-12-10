package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type ecsField struct {
	Type        string   `yaml:"type"`
	Short       string   `yaml:"short"`
	Description string   `yaml:"description"`
	Normalize   []string `yaml:"normalize"`
}

type attribute struct {
	Key         string            `yaml:"key"`
	Type        string            `yaml:"type"`
	Brief       string            `yaml:"brief"`
	Note        string            `yaml:"note,omitempty"`
	Stability   string            `yaml:"stability"`
	Annotations map[string]string `yaml:"annotations"`
}

type definition struct {
	FileFormat string      `yaml:"file_format"`
	Attributes []attribute `yaml:"attributes"`
}

type manifest struct {
	FileFormat  string `yaml:"file_format"`
	SchemaURL   string `yaml:"schema_url"`
	Description string `yaml:"description"`
}

var releaseVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func registryManifest(ecsVersion, apmVersion, schemaBase, schemaSuffix string) (manifest, error) {
	if !releaseVersion.MatchString(ecsVersion) || !releaseVersion.MatchString(apmVersion) {
		return manifest{}, fmt.Errorf("ECS and APM versions must be release versions in MAJOR.MINOR.PATCH form")
	}
	base, err := url.Parse(schemaBase)
	if err != nil || base == nil || (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" || base.RawQuery != "" || base.Fragment != "" || base.User != nil {
		return manifest{}, fmt.Errorf("invalid schema base URL %q: expected an absolute HTTP(S) URL without credentials, query, or fragment", schemaBase)
	}
	if schemaSuffix != "" && (!strings.HasPrefix(schemaSuffix, "/") || strings.ContainsAny(schemaSuffix, "?#") || strings.Contains(schemaSuffix, "..")) {
		return manifest{}, fmt.Errorf("invalid schema URL suffix %q", schemaSuffix)
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/" + ecsVersion + "+apm" + apmVersion + schemaSuffix
	base.RawPath = ""
	return manifest{
		FileFormat:  "definition_manifest/2.0",
		SchemaURL:   base.String(),
		Description: fmt.Sprintf("Elastic Common Schema %s and apm-data %s document fields.", ecsVersion, apmVersion),
	}, nil
}

func main() {
	ecs := flag.String("ecs", "", "path to ECS ecs_flat.yml")
	apm := flag.String("apm", "", "path to apm-data model/modeljson/internal")
	ecsVersion := flag.String("ecs-version", "", "ECS release version (MAJOR.MINOR.PATCH)")
	apmVersion := flag.String("apm-version", "", "apm-data release version (MAJOR.MINOR.PATCH)")
	schemaBase := flag.String("schema-base", "https://example.invalid/elastic-semconv", "base URL for the versioned registry schema URL")
	schemaSuffix := flag.String("schema-suffix", "", "optional path after the version in the schema URL")
	out := flag.String("out", "", "output definition YAML")
	flag.Parse()
	if *ecs == "" || *apm == "" || *ecsVersion == "" || *apmVersion == "" || *out == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: generator -ecs ecs_flat.yml -apm model/modeljson/internal -ecs-version VERSION -apm-version VERSION -out elastic.yaml")
		os.Exit(2)
	}
	if err := run(*ecs, *apm, *out, *ecsVersion, *apmVersion, *schemaBase, *schemaSuffix); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ecsPath, apmPath, outPath, ecsVersion, apmVersion, schemaBase, schemaSuffix string) error {
	registry, err := registryManifest(ecsVersion, apmVersion, schemaBase, schemaSuffix)
	if err != nil {
		return err
	}
	if filepath.Base(outPath) == "manifest.yaml" {
		return fmt.Errorf("definition output cannot be named manifest.yaml")
	}
	data, err := os.ReadFile(ecsPath)
	if err != nil {
		return fmt.Errorf("read ECS: %w", err)
	}
	fields, err := readECS(data)
	if err != nil {
		return err
	}
	apm, err := readAPM(apmPath)
	if err != nil {
		return err
	}
	for key, field := range apm {
		if existing, ok := fields[key]; ok {
			// ECS is the authority for shared fields, including their descriptions.
			existing.Annotations["elastic.apm.type"] = field.Type
			fields[key] = existing
		} else {
			fields[key] = field
		}
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := definition{FileFormat: "definition/2", Attributes: make([]attribute, 0, len(keys))}
	for _, key := range keys {
		result.Attributes = append(result.Attributes, fields[key])
	}
	encoded, err := yaml.Marshal(result)
	if err != nil {
		return fmt.Errorf("encode definition: %w", err)
	}
	manifestData, err := yaml.Marshal(registry)
	if err != nil {
		return fmt.Errorf("encode manifest: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	if err := writeOutput(outPath, encoded); err != nil {
		return err
	}
	if err := writeOutput(filepath.Join(filepath.Dir(outPath), "manifest.yaml"), manifestData); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "generated %d attributes (%d from APM model), registry %s+apm%s\n", len(fields), len(apm), ecsVersion, apmVersion)
	return nil
}

func writeOutput(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".elastic-*.yaml")
	if err != nil {
		return fmt.Errorf("create temporary output: %w", err)
	}
	defer os.Remove(file.Name())
	if err := file.Chmod(0644); err != nil {
		file.Close()
		return fmt.Errorf("set definition permissions: %w", err)
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

func readECS(data []byte) (map[string]attribute, error) {
	var input map[string]ecsField
	if err := yaml.Unmarshal(data, &input); err != nil {
		return nil, fmt.Errorf("parse ECS: %w", err)
	}
	if len(input) == 0 {
		return nil, fmt.Errorf("ECS input has no fields")
	}
	result := make(map[string]attribute, len(input))
	for key, f := range input {
		typ, err := ecsType(f.Type)
		if err != nil {
			return nil, fmt.Errorf("ECS field %q: %w", key, err)
		}
		for _, normalization := range f.Normalize {
			if normalization == "array" && typ != "any" {
				typ += "[]"
				break
			}
		}
		brief := strings.TrimSpace(f.Short)
		if brief == "" {
			brief = strings.TrimSpace(f.Description)
		}
		if brief == "" {
			return nil, fmt.Errorf("ECS field %q has no description", key)
		}
		result[key] = attribute{
			Key: key, Type: typ, Brief: brief, Note: strings.TrimSpace(f.Description),
			Stability: "development", Annotations: map[string]string{"elastic.source": "ecs", "elastic.ecs.type": f.Type},
		}
	}
	return result, nil
}

func ecsType(typ string) (string, error) {
	switch typ {
	case "keyword", "constant_keyword", "wildcard", "match_only_text", "text", "date", "ip", "version":
		return "string", nil
	case "long", "integer", "short", "byte", "unsigned_long":
		return "int", nil
	case "double", "float", "half_float", "scaled_float":
		return "double", nil
	case "boolean":
		return "boolean", nil
	case "object", "nested", "flattened", "geo_point", "geo_shape":
		return "any", nil
	default:
		return "", fmt.Errorf("unsupported type %q", typ)
	}
}

type apmModel struct {
	types  map[string]ast.Expr
	custom map[string]bool
	fields map[string]attribute
}

func readAPM(dir string) (map[string]attribute, error) {
	fset := token.NewFileSet()
	packages, err := parser.ParseDir(fset, dir, func(info os.FileInfo) bool {
		return strings.HasSuffix(info.Name(), ".go") && !strings.HasSuffix(info.Name(), "_test.go") && info.Name() != "marshal_fastjson.go"
	}, 0)
	if err != nil {
		return nil, fmt.Errorf("parse APM model: %w", err)
	}
	pkg, ok := packages["modeljson"]
	if !ok {
		return nil, fmt.Errorf("APM modeljson package not found in %s", dir)
	}
	m := apmModel{types: map[string]ast.Expr{}, custom: map[string]bool{}, fields: map[string]attribute{}}
	for _, file := range pkg.Files {
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if t, ok := spec.(*ast.TypeSpec); ok {
						m.types[t.Name.Name] = t.Type
					}
				}
			case *ast.FuncDecl:
				if d.Name.Name == "MarshalFastJSON" && d.Recv != nil && len(d.Recv.List) == 1 {
					recv := d.Recv.List[0].Type
					if p, ok := recv.(*ast.StarExpr); ok {
						recv = p.X
					}
					if id, ok := recv.(*ast.Ident); ok {
						m.custom[id.Name] = true
					}
				}
			}
		}
	}
	root, ok := m.types["Document"]
	if !ok {
		return nil, fmt.Errorf("APM model has no Document type")
	}
	if err := m.walk("", root, map[string]bool{}); err != nil {
		return nil, err
	}
	if len(m.fields) == 0 {
		return nil, fmt.Errorf("APM model contains no fields")
	}
	return m.fields, nil
}

func (m *apmModel) walk(prefix string, expr ast.Expr, stack map[string]bool) error {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return m.walk(prefix, t.X, stack)
	case *ast.Ident:
		switch t.Name {
		case "any":
			return m.add(prefix, "any")
		case "string":
			return m.add(prefix, "string")
		case "bool":
			return m.add(prefix, "boolean")
		case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64":
			return m.add(prefix, "int")
		case "float32", "float64":
			return m.add(prefix, "double")
		case "Time", "IP":
			return m.add(prefix, "string")
		}
		if m.custom[t.Name] {
			return m.add(prefix, "any")
		}
		underlying, ok := m.types[t.Name]
		if !ok {
			return fmt.Errorf("APM field %q: unknown type %s", prefix, t.Name)
		}
		if stack[t.Name] {
			return m.add(prefix, "any")
		}
		stack[t.Name] = true
		err := m.walk(prefix, underlying, stack)
		delete(stack, t.Name)
		return err
	case *ast.StructType:
		for _, field := range t.Fields.List {
			if field.Tag == nil {
				return fmt.Errorf("APM struct field in %q has no JSON tag", prefix)
			}
			tag, err := strconv.Unquote(field.Tag.Value)
			if err != nil {
				return fmt.Errorf("APM field tag: %w", err)
			}
			name := strings.Split(reflect.StructTag(tag).Get("json"), ",")[0]
			if name == "-" {
				continue
			}
			if name == "" {
				return fmt.Errorf("APM struct field in %q has empty JSON name", prefix)
			}
			key := name
			if prefix != "" {
				key = prefix + "." + name
			}
			if err := m.walk(key, field.Type, stack); err != nil {
				return err
			}
		}
		return nil
	case *ast.ArrayType:
		if id, ok := t.Elt.(*ast.Ident); ok {
			switch id.Name {
			case "string":
				return m.add(prefix, "string[]")
			case "bool":
				return m.add(prefix, "boolean[]")
			case "int", "int32", "int64", "uint", "uint32", "uint64":
				return m.add(prefix, "int[]")
			case "float32", "float64":
				return m.add(prefix, "double[]")
			}
		}
		return m.add(prefix, "any")
	case *ast.MapType, *ast.InterfaceType:
		return m.add(prefix, "any")
	default:
		return fmt.Errorf("APM field %q: unsupported Go type %T", prefix, expr)
	}
}

func (m *apmModel) add(key, typ string) error {
	if key == "" {
		return fmt.Errorf("APM field has empty name")
	}
	if _, exists := m.fields[key]; exists {
		return fmt.Errorf("duplicate APM field %q", key)
	}
	m.fields[key] = attribute{
		Key: key, Type: typ, Brief: "Elastic APM document field " + key + ".",
		Stability: "development", Annotations: map[string]string{"elastic.source": "apm-data"},
	}
	return nil
}
