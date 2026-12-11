package main

import (
	"encoding/json"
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
	Type        string           `yaml:"type"`
	Short       string           `yaml:"short"`
	Description string           `yaml:"description"`
	Normalize   []string         `yaml:"normalize"`
	OTel        []map[string]any `yaml:"otel"`
}

type ecsFieldSet struct {
	Short       string              `yaml:"short"`
	Description string              `yaml:"description"`
	Prefix      string              `yaml:"prefix"`
	Fields      map[string]ecsField `yaml:"fields"`
	Reusable    struct {
		Expected []struct {
			Full string `yaml:"full"`
		} `yaml:"expected"`
	} `yaml:"reusable"`
}

type attribute struct {
	Key         string         `yaml:"key"`
	Type        string         `yaml:"type"`
	Brief       string         `yaml:"brief"`
	Note        string         `yaml:"note,omitempty"`
	Stability   string         `yaml:"stability"`
	Annotations map[string]any `yaml:"annotations"`
}

type definition struct {
	FileFormat      string           `yaml:"file_format"`
	Attributes      []attribute      `yaml:"attributes,omitempty"`
	AttributeGroups []attributeGroup `yaml:"attribute_groups,omitempty"`
	Imports         *registryImports `yaml:"imports,omitempty"`
}

type attributeRef struct {
	Ref string `yaml:"ref"`
}

type attributeGroup struct {
	ID         string         `yaml:"id"`
	Visibility string         `yaml:"visibility"`
	Brief      string         `yaml:"brief"`
	Note       string         `yaml:"note,omitempty"`
	Stability  string         `yaml:"stability"`
	Attributes []attributeRef `yaml:"attributes"`
}

type registryImports struct {
	AttributeGroups []string `yaml:"attribute_groups"`
	Metrics         []string `yaml:"metrics"`
	Spans           []string `yaml:"spans"`
	Events          []string `yaml:"events"`
	Entities        []string `yaml:"entities"`
}

type manifest struct {
	FileFormat   string       `yaml:"file_format"`
	SchemaURL    string       `yaml:"schema_url"`
	Description  string       `yaml:"description"`
	Dependencies []dependency `yaml:"dependencies,omitempty"`
}

type dependency struct {
	SchemaURL    string `yaml:"schema_url"`
	RegistryPath string `yaml:"registry_path"`
}

var releaseVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func registryManifest(registryVersion, ecsVersion, apmVersion, ecsOTelVersion, otelVersion, otelPath, schemaBase string) (manifest, error) {
	for _, version := range []string{registryVersion, ecsVersion, apmVersion, ecsOTelVersion, otelVersion} {
		if !releaseVersion.MatchString(version) {
			return manifest{}, fmt.Errorf("registry and source versions must be release versions in MAJOR.MINOR.PATCH form: %q", version)
		}
	}
	if otelPath == "" {
		return manifest{}, fmt.Errorf("OTel registry path is required")
	}
	base, err := url.Parse(schemaBase)
	if err != nil || base == nil || (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" || base.RawQuery != "" || base.Fragment != "" || base.User != nil {
		return manifest{}, fmt.Errorf("invalid schema base URL %q: expected an absolute HTTP(S) URL without credentials, query, or fragment", schemaBase)
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/" + registryVersion
	base.RawPath = ""
	return manifest{
		FileFormat:   "definition_manifest/2.0",
		SchemaURL:    base.String(),
		Description:  fmt.Sprintf("Elastic Common Schema %s and apm-data %s document fields. ECS OTel alignment: %s; OTel dependency: %s.", ecsVersion, apmVersion, ecsOTelVersion, otelVersion),
		Dependencies: []dependency{{SchemaURL: "https://opentelemetry.io/schemas/" + otelVersion, RegistryPath: otelPath}},
	}, nil
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "lookup" {
		if err := runLookupCommand(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	ecs := flag.String("ecs", "", "path to ECS ecs_flat.yml")
	ecsFieldSets := flag.String("ecs-field-sets", "", "path to ECS ecs_nested.yml")
	apm := flag.String("apm", "", "path to apm-data model/modeljson/internal")
	apmSpec := flag.String("apm-spec", "", "path to apm-data input/elasticapm/docs/spec/v2")
	ecsVersion := flag.String("ecs-version", "", "ECS release version (MAJOR.MINOR.PATCH)")
	apmVersion := flag.String("apm-version", "", "apm-data release version (MAJOR.MINOR.PATCH)")
	registryVersion := flag.String("registry-version", "", "Elastic registry version (MAJOR.MINOR.PATCH)")
	ecsOTelVersion := flag.String("ecs-otel-version", "", "OTel semantic conventions version pinned by ECS")
	otelVersion := flag.String("otel-version", "", "OTel semantic conventions dependency version")
	otelPath := flag.String("otel-registry", "", "OTel dependency registry path")
	schemaBase := flag.String("schema-base", "https://example.invalid/elastic-semconv", "base URL for the versioned registry schema URL")
	splitOut := flag.String("registries-out", "", "directory for separate ECS, APM and combined registries")
	otelResolved := flag.String("otel-resolved", "", "resolved OTel dependency schema")
	flag.Parse()
	if *ecs == "" || *ecsFieldSets == "" || *apm == "" || *apmSpec == "" || *ecsVersion == "" || *apmVersion == "" || *registryVersion == "" || *ecsOTelVersion == "" || *otelVersion == "" || *otelPath == "" || *splitOut == "" || *otelResolved == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: generator -ecs ecs_flat.yml -ecs-field-sets ecs_nested.yml -apm model/modeljson/internal -apm-spec input/elasticapm/docs/spec/v2 -ecs-version VERSION -apm-version VERSION -registry-version VERSION -ecs-otel-version VERSION -otel-version VERSION -otel-registry PATH -otel-resolved FILE -registries-out DIR")
		os.Exit(2)
	}
	if _, err := registryManifest(*registryVersion, *ecsVersion, *apmVersion, *ecsOTelVersion, *otelVersion, *otelPath, *schemaBase); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := generateRegistries(*ecs, *ecsFieldSets, *apm, *apmSpec, *otelResolved, *splitOut, *registryVersion, *ecsVersion, *apmVersion, *ecsOTelVersion, *otelVersion, *otelPath, *schemaBase); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generateRegistries(ecsPath, ecsFieldSetsPath, apmPath, specPath, otelResolved, output, version, ecsVersion, apmVersion, ecsOTelVersion, otelVersion, otelPath, base string) error {
	data, err := os.ReadFile(ecsPath)
	if err != nil {
		return fmt.Errorf("read ECS: %w", err)
	}
	ecs, err := readECS(data)
	if err != nil {
		return err
	}
	fieldSetData, err := os.ReadFile(ecsFieldSetsPath)
	if err != nil {
		return fmt.Errorf("read ECS field sets: %w", err)
	}
	ecsGroups, err := readECSFieldSets(fieldSetData, ecs)
	if err != nil {
		return err
	}
	apm, err := readAPM(apmPath)
	if err != nil {
		return err
	}
	if err := addAPMDescriptions(apm, specPath, apmVersion); err != nil {
		return err
	}
	for _, source := range []struct {
		name, groupBrief, description string
		fields                        map[string]attribute
	}{
		{"ecs", "Elastic Common Schema " + ecsVersion + " fields.", "Fields defined by Elastic Common Schema (ECS) " + ecsVersion + " for describing event data.", ecs},
		{"apm", "Elastic APM data " + apmVersion + " fields.", "Fields from the Elastic APM data " + apmVersion + " Elasticsearch document model.", apm},
	} {
		keys := make([]string, 0, len(source.fields))
		for key := range source.fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		def := definition{FileFormat: "definition/2"}
		for _, key := range keys {
			def.Attributes = append(def.Attributes, source.fields[key])
		}
		if source.name == "ecs" {
			def.AttributeGroups = ecsGroups
		} else {
			group := attributeGroup{ID: "elastic.apm.fields", Visibility: "public", Brief: source.groupBrief, Stability: "development"}
			for _, key := range keys {
				group.Attributes = append(group.Attributes, attributeRef{Ref: key})
			}
			def.AttributeGroups = []attributeGroup{group}
		}
		m := manifest{FileFormat: "definition_manifest/2.0", SchemaURL: strings.TrimRight(base, "/") + "/" + source.name + "/" + version, Description: source.description}
		if err := writeRegistry(filepath.Join(output, source.name), source.name+".yaml", def, m); err != nil {
			return err
		}
	}
	otelData, err := os.ReadFile(otelResolved)
	if err != nil {
		return fmt.Errorf("read resolved OTel registry: %w", err)
	}
	var otel struct {
		SchemaURL string `yaml:"schema_url"`
		Catalog   []struct {
			Key         string `yaml:"key"`
			Annotations struct {
				DependencyResolution struct {
					Exclude bool `yaml:"exclude"`
				} `yaml:"dependency_resolution"`
			} `yaml:"annotations"`
		} `yaml:"attribute_catalog"`
		Registry struct {
			Attributes []int `yaml:"attributes"`
		} `yaml:"registry"`
	}
	if err := yaml.Unmarshal(otelData, &otel); err != nil {
		return fmt.Errorf("parse resolved OTel registry: %w", err)
	}
	otelURL := "https://opentelemetry.io/schemas/" + otelVersion
	if otel.SchemaURL != otelURL || len(otel.Registry.Attributes) == 0 {
		return fmt.Errorf("resolved OTel registry has unexpected identity or no exported attributes")
	}
	group := attributeGroup{ID: "elastic.otel.fields", Visibility: "public", Brief: "OpenTelemetry attributes.", Stability: "development"}
	seen := map[string]bool{}
	for _, index := range otel.Registry.Attributes {
		if index < 0 || index >= len(otel.Catalog) || otel.Catalog[index].Key == "" {
			return fmt.Errorf("invalid OTel attribute catalog reference %d", index)
		}
		key := otel.Catalog[index].Key
		if otel.Catalog[index].Annotations.DependencyResolution.Exclude {
			continue
		}
		if !seen[key] {
			group.Attributes = append(group.Attributes, attributeRef{Ref: key})
			seen[key] = true
		}
	}
	sort.Slice(group.Attributes, func(i, j int) bool { return group.Attributes[i].Ref < group.Attributes[j].Ref })
	otelWrapper := manifest{FileFormat: "definition_manifest/2.0", SchemaURL: strings.TrimRight(base, "/") + "/otel-export/" + version, Description: "OpenTelemetry " + otelVersion + " attributes and signals exported for use by the combined registry.", Dependencies: []dependency{{SchemaURL: otelURL, RegistryPath: otelPath}}}
	otelDef := definition{FileFormat: "definition/2", AttributeGroups: []attributeGroup{group}, Imports: &registryImports{
		Metrics: []string{"*"}, Spans: []string{"*"}, Events: []string{"*"}, Entities: []string{"*"},
	}}
	if err := writeRegistry(filepath.Join(output, "otel-export"), "otel-export.yaml", otelDef, otelWrapper); err != nil {
		return err
	}
	groupImports := make([]string, 0, len(ecsGroups)+2)
	for _, group := range ecsGroups {
		groupImports = append(groupImports, group.ID)
	}
	groupImports = append(groupImports, "elastic.apm.fields", "elastic.otel.fields")
	combined := definition{FileFormat: "definition/2", Imports: &registryImports{
		AttributeGroups: groupImports,
		Metrics:         []string{"*"}, Spans: []string{"*"}, Events: []string{"*"}, Entities: []string{"*"},
	}}
	m := manifest{FileFormat: "definition_manifest/2.0", SchemaURL: strings.TrimRight(base, "/") + "/combined/" + version, Description: fmt.Sprintf("Fields from ECS %s and Elastic APM data %s, combined with OpenTelemetry semantic conventions %s. ECS OpenTelemetry alignment: %s.", ecsVersion, apmVersion, otelVersion, ecsOTelVersion), Dependencies: []dependency{
		{SchemaURL: strings.TrimRight(base, "/") + "/ecs/" + version, RegistryPath: filepath.Join(output, "ecs")},
		{SchemaURL: strings.TrimRight(base, "/") + "/apm/" + version, RegistryPath: filepath.Join(output, "apm")},
		{SchemaURL: strings.TrimRight(base, "/") + "/otel-export/" + version, RegistryPath: filepath.Join(output, "otel-export")},
	}}
	return writeRegistry(filepath.Join(output, "combined"), "combined.yaml", combined, m)
}

func readECSFieldSets(data []byte, fields map[string]attribute) ([]attributeGroup, error) {
	var fieldSets map[string]ecsFieldSet
	if err := yaml.Unmarshal(data, &fieldSets); err != nil {
		return nil, fmt.Errorf("parse ECS field sets: %w", err)
	}
	if len(fieldSets) == 0 {
		return nil, fmt.Errorf("ECS input has no field sets")
	}
	names := make([]string, 0, len(fieldSets))
	for name := range fieldSets {
		names = append(names, name)
	}
	sort.Strings(names)
	owners := make(map[string]string, len(fields))
	for _, name := range names {
		for key := range fieldSets[name].Fields {
			if _, ok := fields[key]; ok {
				if _, exists := owners[key]; !exists {
					owners[key] = name
				}
			}
		}
	}
	covered := make(map[string]bool, len(fields))
	var groups []attributeGroup
	for _, name := range names {
		set := fieldSets[name]
		brief := strings.TrimSpace(set.Short)
		if brief == "" {
			brief = strings.TrimSpace(set.Description)
		}
		if brief == "" {
			return nil, fmt.Errorf("ECS field set %q has no description", name)
		}
		group := attributeGroup{ID: name, Visibility: "public", Brief: brief, Note: strings.TrimSpace(set.Description), Stability: "development"}
		members := make(map[string]bool)
		for key := range set.Fields {
			if _, ok := fields[key]; ok {
				members[key] = true
			}
			if set.Prefix != "" && strings.HasPrefix(key, set.Prefix) {
				for _, reuse := range set.Reusable.Expected {
					reusedKey := reuse.Full + "." + strings.TrimPrefix(key, set.Prefix)
					if _, ok := fields[reusedKey]; ok {
						members[reusedKey] = true
					}
				}
			}
		}
		keys := make([]string, 0, len(members))
		for key := range members {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			group.Attributes = append(group.Attributes, attributeRef{Ref: key})
			covered[key] = true
			if _, ok := owners[key]; !ok {
				owners[key] = group.ID
			}
		}
		if len(group.Attributes) > 0 {
			groups = append(groups, group)
		}
	}
	for key, field := range fields {
		if !covered[key] {
			return nil, fmt.Errorf("ECS field %q is not in any field set", key)
		}
		if field.Annotations == nil {
			field.Annotations = make(map[string]any)
		}
		field.Annotations["elastic.ecs.field_set"] = owners[key]
		fields[key] = field
	}
	return groups, nil
}

func writeRegistry(dir, name string, def definition, m manifest) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create registry directory: %w", err)
	}
	for _, file := range []struct {
		name string
		data any
	}{{name, def}, {"manifest.yaml", m}} {
		data, err := yaml.Marshal(file.data)
		if err != nil {
			return fmt.Errorf("encode %s: %w", file.name, err)
		}
		if err := writeOutput(filepath.Join(dir, file.name), data); err != nil {
			return err
		}
	}
	return nil
}

func run(ecsPath, apmPath, apmSpecPath, outPath, registryVersion, ecsVersion, apmVersion, ecsOTelVersion, otelVersion, otelPath, schemaBase string) error {
	registry, err := registryManifest(registryVersion, ecsVersion, apmVersion, ecsOTelVersion, otelVersion, otelPath, schemaBase)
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
	if err := addAPMDescriptions(apm, apmSpecPath, apmVersion); err != nil {
		return err
	}
	for key, field := range apm {
		if existing, ok := fields[key]; ok {
			existing.Annotations["elastic.apm.type"] = field.Type
			if source, ok := field.Annotations["elastic.apm.description_source"]; ok {
				existing.Annotations["elastic.ecs.brief"] = existing.Brief
				existing.Brief = field.Brief
				existing.Annotations["elastic.apm.description_source"] = source
			}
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
	fmt.Fprintf(os.Stderr, "generated %d attributes (%d from APM model), registry %s\n", len(fields), len(apm), registryVersion)
	return nil
}

type intakeProperty struct {
	Description string                    `json:"description"`
	Properties  map[string]intakeProperty `json:"properties"`
}

// These roots correspond to decoder mappings; unrelated intake paths may be transformed.
func addAPMDescriptions(fields map[string]attribute, specDir, apmVersion string) error {
	specs := []struct {
		name string
		root []string
		dest string
	}{
		{"transaction", nil, "transaction"},
		{"span", nil, "span"},
		{"span", []string{"context", "db"}, "span.db"},
		{"span", []string{"context", "destination", "service"}, "span.destination.service"},
		{"span", []string{"context", "message"}, "span.message"},
		{"transaction", []string{"context", "message"}, "transaction.message"},
		{"error", nil, "error"},
		{"metadata", []string{"cloud"}, "cloud"},
		{"metadata", []string{"service"}, "service"},
		{"metadata", []string{"service", "agent"}, "agent"},
		{"metadata", []string{"process"}, "process"},
		{"metadata", []string{"network"}, "network"},
		{"metadata", []string{"user"}, "user"},
		{"metricset", []string{"span"}, "span"},
		{"metricset", []string{"transaction"}, "transaction"},
	}
	schemas := make(map[string]intakeProperty)
	for _, spec := range specs {
		schema, loaded := schemas[spec.name]
		if !loaded {
			path := filepath.Join(specDir, spec.name+".json")
			data, err := os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("read APM intake schema %s: %w", path, err)
			}
			if err := json.Unmarshal(data, &schema); err != nil {
				return fmt.Errorf("parse APM intake schema %s: %w", path, err)
			}
			if schema.Properties == nil {
				return fmt.Errorf("APM intake schema %s has no properties", path)
			}
			schemas[spec.name] = schema
		}
		pointer := ""
		for _, name := range spec.root {
			var ok bool
			schema, ok = schema.Properties[name]
			if !ok {
				return fmt.Errorf("APM intake schema %s.json has no property %q", spec.name, strings.Join(spec.root, "."))
			}
			pointer += "/properties/" + name
		}
		applyAPMDescriptions(fields, schema, spec.dest, spec.name+".json", pointer, apmVersion)
	}
	return nil
}

func applyAPMDescriptions(fields map[string]attribute, schema intakeProperty, prefix, filename, pointer, apmVersion string) {
	keys := make([]string, 0, len(schema.Properties))
	for key := range schema.Properties {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, name := range keys {
		if pointer == "" && name == "context" {
			continue
		}
		property := schema.Properties[name]
		key := prefix + "." + name
		source := pointer + "/properties/" + strings.ReplaceAll(strings.ReplaceAll(name, "~", "~0"), "/", "~1")
		if field, ok := fields[key]; ok && strings.TrimSpace(property.Description) != "" {
			if _, described := field.Annotations["elastic.apm.description_source"]; !described {
				field.Brief = strings.TrimSpace(property.Description)
				field.Annotations["elastic.apm.description_source"] = "https://github.com/elastic/apm-data/blob/v" + apmVersion + "/input/elasticapm/docs/spec/v2/" + filename + "#" + source
				fields[key] = field
			}
		}
		applyAPMDescriptions(fields, property, key, filename, source, apmVersion)
	}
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
		if excludedDocumentField(key) {
			continue
		}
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
		annotations := map[string]any{"elastic.source": "ecs", "elastic.ecs.type": f.Type}
		if len(f.OTel) > 0 {
			annotations["elastic.ecs.otel"] = f.OTel
		}
		result[key] = attribute{
			Key: key, Type: typ, Brief: brief, Note: strings.TrimSpace(f.Description),
			Stability: "development", Annotations: annotations,
		}
	}
	return result, nil
}

func excludedDocumentField(key string) bool {
	return key == "@timestamp" || key == "_doc_count"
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
			if excludedDocumentField(key) {
				continue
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
		Stability: "development", Annotations: map[string]any{"elastic.source": "apm-data"},
	}
	return nil
}
