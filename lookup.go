package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	defaultLookupIndex = "semantic_conventions"
	lookupBatchSize    = 500
)

var validIndexName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

type registryList []string

func (r *registryList) String() string {
	return strings.Join(*r, ", ")
}

func (r *registryList) Set(value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("registry path cannot be empty")
	}
	*r = append(*r, value)
	return nil
}

type lookupRow struct {
	DocumentID       string   `json:"-"`
	SchemaURL        string   `json:"schema_url"`
	Registry         string   `json:"registry"`
	RegistryVersion  string   `json:"registry_version"`
	Kind             string   `json:"kind"`
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Type             string   `json:"type"`
	DataType         string   `json:"data_type"`
	SpanKind         string   `json:"span_kind"`
	Instrument       string   `json:"instrument"`
	Unit             string   `json:"unit"`
	Brief            string   `json:"brief"`
	Note             string   `json:"note"`
	Stability        string   `json:"stability"`
	Deprecated       bool     `json:"deprecated"`
	ProvenanceSource int      `json:"provenance_source"`
	Source           string   `json:"source"`
	SourceSchemaURL  string   `json:"source_schema_url"`
	SourceVersion    string   `json:"source_version"`
	AttributeKeys    []string `json:"attribute_keys"`
	IdentityKeys     []string `json:"identity_attribute_keys"`
	DescriptionKeys  []string `json:"description_attribute_keys"`
	BodyFieldKeys    []string `json:"body_field_attribute_keys"`
	EntityTypes      []string `json:"entity_types"`
	ExamplesJSON     string   `json:"examples_json"`
	AnnotationsJSON  string   `json:"annotations_json"`
	DeprecatedJSON   string   `json:"deprecated_json"`
	DefinitionJSON   string   `json:"definition_json"`
}

type resolvedRegistry struct {
	schemaURL     string
	dependencies  []string
	attributeList []any
	registry      map[string]any
	refinements   map[string]any
}

func runLookupCommand(args []string) error {
	insecureDefault, err := environmentBool("ELASTICSEARCH_INSECURE_SKIP_VERIFY")
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("lookup", flag.ContinueOnError)
	var registries registryList
	flags.Var(&registries, "registry", "resolved registry file, package directory, or definition registry directory (repeatable)")
	config := flags.String("weaver-config", "", "Weaver configuration used to resolve definition registries")
	weaver := flags.String("weaver", "weaver", "Weaver executable")
	out := flags.String("out", "", "NDJSON output path, or - for stdout")
	esURL := flags.String("elasticsearch-url", os.Getenv("ELASTICSEARCH_URL"), "Elasticsearch endpoint (also ELASTICSEARCH_URL)")
	insecure := flags.Bool("elasticsearch-insecure", insecureDefault, "skip TLS certificate verification (also ELASTICSEARCH_INSECURE_SKIP_VERIFY)")
	index := flags.String("index", defaultLookupIndex, "Elasticsearch lookup index name")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	if len(registries) == 0 {
		return errors.New("-registry is required")
	}
	if *out == "" && *esURL == "" {
		return errors.New("-out or -elasticsearch-url is required")
	}
	if !validIndexName.MatchString(*index) {
		return fmt.Errorf("invalid Elasticsearch index name %q", *index)
	}

	rows, err := lookupRows(registries, *config, *weaver)
	if err != nil {
		return err
	}
	if *out != "" {
		if err := writeLookupNDJSON(*out, rows); err != nil {
			return err
		}
	}
	if *esURL != "" {
		client, err := newElasticsearchClient(*esURL, *insecure)
		if err != nil {
			return err
		}
		if err := client.indexLookupRows(*index, rows); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "indexed %d semantic conventions into %s\n", len(rows), *index)
	}
	return nil
}

func environmentBool(name string) (bool, error) {
	value := os.Getenv(name)
	if value == "" {
		return false, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("invalid %s value %q: expected a boolean", name, value)
	}
	return parsed, nil
}

func lookupRows(registries []string, config, weaver string) ([]lookupRow, error) {
	all := make([]lookupRow, 0)
	seen := make(map[string]bool)
	for _, registry := range registries {
		data, err := loadResolvedRegistry(registry, config, weaver)
		if err != nil {
			return nil, err
		}
		rows, err := flattenResolvedRegistry(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", registry, err)
		}
		for _, row := range rows {
			key := row.SchemaURL + "\x00" + row.Kind + "\x00" + row.ID + "\x00" + row.SourceSchemaURL + "\x00" + row.DefinitionJSON
			if !seen[key] {
				all = append(all, row)
				seen[key] = true
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		left := all[i].SchemaURL + "\x00" + all[i].Kind + "\x00" + all[i].ID + "\x00" + all[i].SourceSchemaURL + "\x00" + all[i].DefinitionJSON
		right := all[j].SchemaURL + "\x00" + all[j].Kind + "\x00" + all[j].ID + "\x00" + all[j].SourceSchemaURL + "\x00" + all[j].DefinitionJSON
		return left < right
	})
	duplicates := make(map[string]int)
	for i := range all {
		identity := all[i].SchemaURL + "\x00" + all[i].Kind + "\x00" + all[i].ID + "\x00" + all[i].SourceSchemaURL
		duplicates[identity]++
		n := duplicates[identity]
		if n > 1 {
			identity += "\x00" + strconv.Itoa(n)
		}
		sum := sha256.Sum256([]byte(identity))
		all[i].DocumentID = hex.EncodeToString(sum[:])
	}
	return all, nil
}

func loadResolvedRegistry(registry, config, weaver string) ([]byte, error) {
	if parsed, err := url.Parse(registry); err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") {
		data, err := fetchResolvedRegistry(registry)
		if err != nil {
			return nil, err
		}
		return validateResolvedRegistry(data, registry)
	}
	info, err := os.Stat(registry)
	if err != nil {
		return nil, fmt.Errorf("stat registry %s: %w", registry, err)
	}
	if !info.IsDir() {
		data, err := os.ReadFile(registry)
		if err != nil {
			return nil, fmt.Errorf("read resolved registry %s: %w", registry, err)
		}
		return validateResolvedRegistry(data, registry)
	}
	if data, err := os.ReadFile(filepath.Join(registry, "resolved.yaml")); err == nil {
		return validateResolvedRegistry(data, filepath.Join(registry, "resolved.yaml"))
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read resolved registry: %w", err)
	}

	output, err := os.MkdirTemp("", "semantic-conventions-lookup-*")
	if err != nil {
		return nil, fmt.Errorf("create Weaver output directory: %w", err)
	}
	defer os.RemoveAll(output)
	args := []string{"registry", "package", "--v2", "--include-unreferenced"}
	if config != "" {
		args = append(args, "--config", config)
	}
	args = append(args, "-r", registry, "-o", output, "--resolved-registry-uri", "resolved.yaml")
	command := exec.Command(weaver, args...)
	combined, err := command.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("resolve registry %s with Weaver: %w\n%s", registry, err, strings.TrimSpace(string(combined)))
	}
	data, err := os.ReadFile(filepath.Join(output, "resolved.yaml"))
	if err != nil {
		return nil, fmt.Errorf("read Weaver resolved registry: %w", err)
	}
	return validateResolvedRegistry(data, registry)
}

func fetchResolvedRegistry(location string) ([]byte, error) {
	response, err := http.Get(location)
	if err != nil {
		return nil, fmt.Errorf("fetch resolved registry %s: %w", location, err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("read resolved registry %s: %w", location, err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("fetch resolved registry %s: %s: %s", location, response.Status, strings.TrimSpace(string(data)))
	}
	return data, nil
}

func validateResolvedRegistry(data []byte, location string) ([]byte, error) {
	var metadata struct {
		FileFormat string `yaml:"file_format"`
	}
	if err := yaml.Unmarshal(data, &metadata); err != nil {
		return nil, fmt.Errorf("parse registry %s: %w", location, err)
	}
	if metadata.FileFormat != "resolved/2.0" {
		return nil, fmt.Errorf("registry %s has file_format %q; expected resolved/2.0", location, metadata.FileFormat)
	}
	return data, nil
}

func flattenResolvedRegistry(data []byte) ([]lookupRow, error) {
	registry, err := parseResolvedRegistry(data)
	if err != nil {
		return nil, err
	}
	rows := make([]lookupRow, 0, len(registry.attributeList))
	for position, raw := range registry.attributeList {
		attribute, ok := asMap(raw)
		if !ok {
			return nil, fmt.Errorf("attribute_catalog entry %d is not an object", position)
		}
		row, err := registryRow(registry, "attribute", attribute)
		if err != nil {
			return nil, fmt.Errorf("attribute_catalog entry %d: %w", position, err)
		}
		rows = append(rows, row)
	}

	for _, section := range []struct {
		key  string
		kind string
	}{
		{"attribute_groups", "attribute_group"},
		{"spans", "span"},
		{"metrics", "metric"},
		{"events", "event"},
		{"entities", "entity"},
	} {
		seen := make(map[string]bool)
		for _, definitions := range []map[string]any{registry.registry, registry.refinements} {
			items, ok := asSlice(definitions[section.key])
			if !ok {
				continue
			}
			for position, raw := range items {
				definition, ok := asMap(raw)
				if !ok {
					return nil, fmt.Errorf("%s entry %d is not an object", section.key, position)
				}
				row, err := registryRow(registry, section.kind, definition)
				if err != nil {
					return nil, fmt.Errorf("%s entry %d: %w", section.key, position, err)
				}
				key := row.ID + "\x00" + strconv.Itoa(row.ProvenanceSource)
				if !seen[key] {
					rows = append(rows, row)
					seen[key] = true
				}
			}
		}
	}
	return rows, nil
}

func parseResolvedRegistry(data []byte) (resolvedRegistry, error) {
	var root map[string]any
	if err := yaml.Unmarshal(data, &root); err != nil {
		return resolvedRegistry{}, fmt.Errorf("parse resolved registry: %w", err)
	}
	format, _ := root["file_format"].(string)
	if format != "resolved/2.0" {
		return resolvedRegistry{}, fmt.Errorf("file format is %q, expected resolved/2.0", format)
	}
	schemaURL, _ := root["schema_url"].(string)
	if schemaURL == "" {
		return resolvedRegistry{}, errors.New("resolved registry has no schema_url")
	}
	attributes, ok := asSlice(root["attribute_catalog"])
	if !ok {
		return resolvedRegistry{}, errors.New("resolved registry has no attribute_catalog")
	}
	dependencyValues, _ := asSlice(root["dependencies"])
	dependencies := make([]string, 0, len(dependencyValues))
	for _, value := range dependencyValues {
		if dependency, ok := value.(string); ok {
			dependencies = append(dependencies, dependency)
		}
	}
	registry, _ := asMap(root["registry"])
	refinements, _ := asMap(root["refinements"])
	return resolvedRegistry{
		schemaURL: schemaURL, dependencies: dependencies,
		attributeList: attributes, registry: registry, refinements: refinements,
	}, nil
}

func registryRow(registry resolvedRegistry, kind string, definition map[string]any) (lookupRow, error) {
	id := definitionIdentity(kind, definition)
	if id == "" {
		return lookupRow{}, fmt.Errorf("%s has no identifier", kind)
	}
	name := stringValue(definition["name"])
	if name == "" {
		name = id
	}
	typ := stringValue(definition["type"])
	dataType := ""
	if kind == "attribute" {
		dataType = semanticType(definition["type"])
	}
	deprecatedJSON, err := jsonText(definition["deprecated"])
	if err != nil {
		return lookupRow{}, err
	}
	annotationsJSON, err := jsonText(definition["annotations"])
	if err != nil {
		return lookupRow{}, err
	}
	examplesJSON, err := jsonText(definition["examples"])
	if err != nil {
		return lookupRow{}, err
	}
	definitionJSON, err := jsonText(definition)
	if err != nil {
		return lookupRow{}, err
	}
	source, sourceURL, provenance := definitionSource(registry, definition)
	attributeKeys, err := resolvedAttributeKeys(definition["attributes"], registry.attributeList)
	if err != nil {
		return lookupRow{}, err
	}
	identityKeys, err := resolvedAttributeKeys(definition["identity"], registry.attributeList)
	if err != nil {
		return lookupRow{}, err
	}
	descriptionKeys, err := resolvedAttributeKeys(definition["description"], registry.attributeList)
	if err != nil {
		return lookupRow{}, err
	}
	bodyFieldKeys, err := resolvedAttributeKeys(definition["body_fields"], registry.attributeList)
	if err != nil {
		return lookupRow{}, err
	}
	entityTypes := make([]string, 0)
	if associations, ok := asSlice(definition["entity_associations"]); ok {
		for _, raw := range associations {
			association, ok := asMap(raw)
			if ok && stringValue(association["type"]) != "" {
				entityTypes = append(entityTypes, stringValue(association["type"]))
			}
		}
	}
	registryName, registryVersion := registryIdentity(registry.schemaURL)
	return lookupRow{
		SchemaURL: registry.schemaURL, Registry: registryName, RegistryVersion: registryVersion,
		Kind: kind, ID: id, Name: name, Type: typ, DataType: dataType,
		SpanKind: stringValue(definition["kind"]), Instrument: stringValue(definition["instrument"]),
		Unit: stringValue(definition["unit"]), Brief: strings.TrimSpace(stringValue(definition["brief"])),
		Note: strings.TrimSpace(stringValue(definition["note"])), Stability: stringValue(definition["stability"]),
		Deprecated: definition["deprecated"] != nil, ProvenanceSource: provenance, Source: source,
		SourceSchemaURL: sourceURL, SourceVersion: schemaVersion(sourceURL), AttributeKeys: attributeKeys,
		IdentityKeys: identityKeys, DescriptionKeys: descriptionKeys, BodyFieldKeys: bodyFieldKeys,
		EntityTypes: entityTypes, ExamplesJSON: examplesJSON, AnnotationsJSON: annotationsJSON,
		DeprecatedJSON: deprecatedJSON, DefinitionJSON: definitionJSON,
	}, nil
}

func definitionIdentity(kind string, definition map[string]any) string {
	for _, key := range map[string][]string{
		"attribute":       {"key"},
		"attribute_group": {"id"},
		"span":            {"id", "type"},
		"metric":          {"id", "name"},
		"event":           {"id", "name"},
		"entity":          {"id", "type"},
	}[kind] {
		if value := stringValue(definition[key]); value != "" {
			return value
		}
	}
	return stringValue(definition["name"])
}

func definitionSource(registry resolvedRegistry, definition map[string]any) (string, string, int) {
	sourceURL := registry.schemaURL
	sourceIndex := -1
	if provenance, ok := asMap(definition["provenance"]); ok {
		sourceIndex = intValue(provenance["source"], -1)
		if sourceIndex >= 0 && sourceIndex < len(registry.dependencies) {
			sourceURL = registry.dependencies[sourceIndex]
		}
	}
	source := ""
	if annotations, ok := asMap(definition["annotations"]); ok {
		for _, key := range []string{"elastic.source", "source"} {
			if value := stringValue(annotations[key]); value != "" {
				source = value
				break
			}
		}
	}
	if source == "" {
		name, _ := registryIdentity(sourceURL)
		source = name
	}
	return source, sourceURL, sourceIndex
}

func resolvedAttributeKeys(raw any, catalog []any) ([]string, error) {
	values, ok := asSlice(raw)
	if !ok {
		return []string{}, nil
	}
	keys := make([]string, 0, len(values))
	for _, value := range values {
		switch typed := value.(type) {
		case int:
			key, err := catalogAttributeKey(catalog, typed)
			if err != nil {
				return nil, err
			}
			keys = append(keys, key)
		default:
			ref, ok := asMap(value)
			if !ok {
				return nil, fmt.Errorf("attribute reference %v has unsupported type", value)
			}
			if key := stringValue(ref["key"]); key != "" {
				keys = append(keys, key)
				continue
			}
			if reference := stringValue(ref["ref"]); reference != "" {
				keys = append(keys, reference)
				continue
			}
			base := intValue(ref["base"], -1)
			key, err := catalogAttributeKey(catalog, base)
			if err != nil {
				return nil, err
			}
			keys = append(keys, key)
		}
	}
	return keys, nil
}

func catalogAttributeKey(catalog []any, index int) (string, error) {
	if index < 0 || index >= len(catalog) {
		return "", fmt.Errorf("attribute catalog reference %d is out of range", index)
	}
	attribute, ok := asMap(catalog[index])
	if !ok {
		return "", fmt.Errorf("attribute catalog entry %d is not an object", index)
	}
	key := stringValue(attribute["key"])
	if key == "" {
		return "", fmt.Errorf("attribute catalog entry %d has no key", index)
	}
	return key, nil
}

func semanticType(value any) string {
	if value == nil {
		return ""
	}
	if scalar := stringValue(value); scalar != "" {
		return scalar
	}
	object, ok := asMap(value)
	if !ok {
		return fmt.Sprintf("%v", value)
	}
	if members, ok := asSlice(object["members"]); ok && len(members) > 0 {
		return "enum"
	}
	return "complex"
}

func registryIdentity(schemaURL string) (string, string) {
	parsed, err := url.Parse(schemaURL)
	if err != nil {
		return "", schemaVersion(schemaURL)
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	version := schemaVersion(schemaURL)
	if len(parts) < 2 {
		return strings.Join(parts, "/"), version
	}
	return parts[len(parts)-2], version
}

func schemaVersion(schemaURL string) string {
	parsed, err := url.Parse(schemaURL)
	if err != nil {
		parts := strings.Split(strings.TrimRight(schemaURL, "/"), "/")
		return parts[len(parts)-1]
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) == 0 {
		return ""
	}
	return parts[len(parts)-1]
}

func jsonText(value any) (string, error) {
	if value == nil {
		return "", nil
	}
	encoded, err := json.Marshal(jsonCompatible(value))
	if err != nil {
		return "", fmt.Errorf("encode flattened metadata: %w", err)
	}
	return string(encoded), nil
}

func jsonCompatible(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, child := range typed {
			result[key] = jsonCompatible(child)
		}
		return result
	case map[any]any:
		result := make(map[string]any, len(typed))
		for key, child := range typed {
			result[fmt.Sprint(key)] = jsonCompatible(child)
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for index, child := range typed {
			result[index] = jsonCompatible(child)
		}
		return result
	default:
		return value
	}
}

func asMap(value any) (map[string]any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		return typed, true
	case map[any]any:
		result := make(map[string]any, len(typed))
		for key, child := range typed {
			result[fmt.Sprint(key)] = child
		}
		return result, true
	default:
		return nil, false
	}
}

func asSlice(value any) ([]any, bool) {
	typed, ok := value.([]any)
	return typed, ok
}

func stringValue(value any) string {
	typed, _ := value.(string)
	return typed
}

func intValue(value any, fallback int) int {
	switch typed := value.(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case uint64:
		return int(typed)
	default:
		return fallback
	}
}

func writeLookupNDJSON(path string, rows []lookupRow) error {
	var data bytes.Buffer
	writer := io.Writer(os.Stdout)
	if path != "-" {
		writer = &data
	}
	encoder := json.NewEncoder(writer)
	encoder.SetEscapeHTML(false)
	for _, row := range rows {
		if err := encoder.Encode(row); err != nil {
			return fmt.Errorf("write NDJSON: %w", err)
		}
	}
	if path != "-" {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return fmt.Errorf("create output directory: %w", err)
		}
		if err := writeOutput(path, data.Bytes()); err != nil {
			return err
		}
	}
	fmt.Fprintf(os.Stderr, "wrote %d semantic conventions\n", len(rows))
	return nil
}

type elasticsearchClient struct {
	baseURL string
	client  *http.Client
	apiKey  string
	user    string
	pass    string
}

func newElasticsearchClient(location string, insecureSkipVerify bool) (*elasticsearchClient, error) {
	parsed, err := url.Parse(location)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, fmt.Errorf("invalid Elasticsearch URL %q: expected an absolute HTTP(S) URL without credentials, query, or fragment", location)
	}
	apiKey := os.Getenv("ELASTICSEARCH_API_KEY")
	user := os.Getenv("ELASTICSEARCH_USERNAME")
	pass := os.Getenv("ELASTICSEARCH_PASSWORD")
	if apiKey != "" && (user != "" || pass != "") {
		return nil, errors.New("set either ELASTICSEARCH_API_KEY or ELASTICSEARCH_USERNAME/ELASTICSEARCH_PASSWORD, not both")
	}
	if (user == "") != (pass == "") {
		return nil, errors.New("ELASTICSEARCH_USERNAME and ELASTICSEARCH_PASSWORD must be set together")
	}
	client := http.DefaultClient
	if insecureSkipVerify {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		tlsConfig := &tls.Config{}
		if transport.TLSClientConfig != nil {
			tlsConfig = transport.TLSClientConfig.Clone()
		}
		tlsConfig.InsecureSkipVerify = true
		transport.TLSClientConfig = tlsConfig
		client = &http.Client{Transport: transport}
	}
	return &elasticsearchClient{
		baseURL: strings.TrimRight(location, "/"), client: client,
		apiKey: apiKey, user: user, pass: pass,
	}, nil
}

func (c *elasticsearchClient) indexLookupRows(index string, rows []lookupRow) error {
	exists, err := c.lookupIndexExists(index)
	if err != nil {
		return err
	}
	if !exists {
		if err := c.createLookupIndex(index); err != nil {
			return err
		}
	}
	for start := 0; start < len(rows); start += lookupBatchSize {
		end := start + lookupBatchSize
		if end > len(rows) {
			end = len(rows)
		}
		if err := c.bulkIndex(index, rows[start:end]); err != nil {
			return err
		}
	}
	_, _, err = c.request(http.MethodPost, "/"+url.PathEscape(index)+"/_refresh", nil)
	return err
}

func (c *elasticsearchClient) lookupIndexExists(index string) (bool, error) {
	status, _, err := c.request(http.MethodHead, "/"+url.PathEscape(index), nil)
	if err != nil && status != http.StatusNotFound {
		return false, err
	}
	if status == http.StatusNotFound {
		return false, nil
	}
	var settings map[string]struct {
		Settings map[string]string `json:"settings"`
	}
	_, body, err := c.request(http.MethodGet, "/"+url.PathEscape(index)+"/_settings?flat_settings=true&filter_path=*.settings.index.mode", nil)
	if err != nil {
		return false, fmt.Errorf("get lookup index %s settings: %w", index, err)
	}
	if err := json.Unmarshal(body, &settings); err != nil {
		return false, fmt.Errorf("parse lookup index %s settings: %w", index, err)
	}
	if settings[index].Settings["index.mode"] != "lookup" {
		return false, fmt.Errorf("index %s is not a lookup index", index)
	}
	return true, nil
}

func (c *elasticsearchClient) createLookupIndex(index string) error {
	body, err := json.Marshal(map[string]any{
		"settings": map[string]any{
			"index.mode": "lookup",
		},
		"mappings": map[string]any{
			"dynamic": "strict",
			"properties": map[string]any{
				"schema_url":                 keywordMapping(),
				"registry":                   keywordMapping(),
				"registry_version":           keywordMapping(),
				"kind":                       keywordMapping(),
				"id":                         keywordMapping(),
				"name":                       keywordMapping(),
				"type":                       keywordMapping(),
				"data_type":                  keywordMapping(),
				"span_kind":                  keywordMapping(),
				"instrument":                 keywordMapping(),
				"unit":                       keywordMapping(),
				"brief":                      storedTextMapping(),
				"note":                       storedTextMapping(),
				"stability":                  keywordMapping(),
				"deprecated":                 map[string]string{"type": "boolean"},
				"provenance_source":          map[string]string{"type": "integer"},
				"source":                     keywordMapping(),
				"source_schema_url":          keywordMapping(),
				"source_version":             keywordMapping(),
				"attribute_keys":             keywordMapping(),
				"identity_attribute_keys":    keywordMapping(),
				"description_attribute_keys": keywordMapping(),
				"body_field_attribute_keys":  keywordMapping(),
				"entity_types":               keywordMapping(),
				"examples_json":              storedTextMapping(),
				"annotations_json":           storedTextMapping(),
				"deprecated_json":            storedTextMapping(),
				"definition_json":            storedTextMapping(),
			},
		},
	})
	if err != nil {
		return fmt.Errorf("encode lookup index definition: %w", err)
	}
	status, response, err := c.request(http.MethodPut, "/"+url.PathEscape(index), body)
	if err != nil {
		return fmt.Errorf("create lookup index %s (status %d): %w: %s", index, status, err, strings.TrimSpace(string(response)))
	}
	return nil
}

func keywordMapping() map[string]string {
	return map[string]string{"type": "keyword"}
}

func storedTextMapping() map[string]any {
	return map[string]any{"type": "text", "index": false}
}

func (c *elasticsearchClient) bulkIndex(index string, rows []lookupRow) error {
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	for _, row := range rows {
		metadata := map[string]any{"index": map[string]any{"_index": index, "_id": row.DocumentID}}
		if err := encoder.Encode(metadata); err != nil {
			return fmt.Errorf("encode bulk metadata: %w", err)
		}
		if err := encoder.Encode(row); err != nil {
			return fmt.Errorf("encode bulk document: %w", err)
		}
	}
	status, response, err := c.request(http.MethodPost, "/_bulk", body.Bytes())
	if err != nil {
		return fmt.Errorf("bulk index semantic conventions (status %d): %w: %s", status, err, strings.TrimSpace(string(response)))
	}
	var result struct {
		Errors bool `json:"errors"`
		Items  []struct {
			Index struct {
				Status int             `json:"status"`
				Error  json.RawMessage `json:"error"`
			} `json:"index"`
		} `json:"items"`
	}
	if err := json.Unmarshal(response, &result); err != nil {
		return fmt.Errorf("parse bulk response: %w: %s", err, strings.TrimSpace(string(response)))
	}
	if result.Errors {
		for _, item := range result.Items {
			if item.Index.Status >= 300 {
				return fmt.Errorf("bulk index item failed with status %d: %s", item.Index.Status, string(item.Index.Error))
			}
		}
		return errors.New("bulk index reported item errors without an item failure")
	}
	return nil
}

func (c *elasticsearchClient) request(method, path string, body []byte) (int, []byte, error) {
	request, err := http.NewRequest(method, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, fmt.Errorf("create Elasticsearch request: %w", err)
	}
	if body != nil {
		contentType := "application/json"
		if path == "/_bulk" {
			contentType = "application/x-ndjson"
		}
		request.Header.Set("Content-Type", contentType)
	}
	if c.apiKey != "" {
		request.Header.Set("Authorization", "ApiKey "+c.apiKey)
	} else if c.user != "" || c.pass != "" {
		request.SetBasicAuth(c.user, c.pass)
	}
	request.Header.Set("Accept", "application/json")
	response, err := c.client.Do(request)
	if err != nil {
		return 0, nil, fmt.Errorf("Elasticsearch request %s %s: %w", method, path, err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return response.StatusCode, nil, fmt.Errorf("read Elasticsearch response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return response.StatusCode, data, fmt.Errorf("Elasticsearch returned %s", response.Status)
	}
	return response.StatusCode, data, nil
}
