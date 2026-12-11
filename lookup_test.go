package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const lookupFixture = `file_format: resolved/2.0
schema_url: https://example.test/schemas/combined/1.2.3
attribute_catalog:
- key: http.request.method
  type:
    members:
    - id: get
      value: GET
      stability: stable
  stability: stable
  examples: [GET]
  brief: HTTP request method.
  annotations:
    source: otel
  provenance:
    source: 0
- key: user.id
  type: string
  brief: User identifier.
  stability: development
  annotations:
    elastic.source: ecs
  provenance:
    source: 1
registry:
  attributes: []
  attribute_groups:
  - id: example.fields
    attributes:
    - base: 1
      requirement_level: recommended
    brief: Example fields.
    stability: development
  spans:
  - type: db.client
    kind: client
    attributes:
    - base: 0
      requirement_level: required
    brief: Database client call.
    stability: stable
    provenance:
      source: 0
  metrics:
  - name: http.server.request.duration
    instrument: histogram
    unit: s
    attributes:
    - base: 0
    stability: stable
    brief: Request duration.
    provenance:
      source: 0
  events:
  - name: example.created
    attributes:
    - base: 1
    brief: Example created.
    stability: development
    provenance:
      source: 1
  entities:
  - type: service.instance
    identity: [1]
    description:
    - base: 0
    brief: A service instance.
    stability: stable
    entity_associations:
    - type: service
    provenance:
      source: 0
refinements:
  spans:
  - id: db.client
    type: db.client
    kind: client
    attributes:
    - base: 0
      requirement_level: required
    brief: Database client call.
    stability: stable
    provenance:
      source: 0
dependencies:
- https://opentelemetry.io/schemas/1.45.0
- https://example.test/schemas/ecs/9.6.0
`

func TestFlattenResolvedRegistry(t *testing.T) {
	rows, err := flattenResolvedRegistry([]byte(lookupFixture))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 7 {
		t.Fatalf("got %d rows, want 7: %+v", len(rows), rows)
	}
	byID := make(map[string]lookupRow)
	for _, row := range rows {
		byID[row.Kind+"/"+row.ID] = row
	}
	attribute := byID["attribute/http.request.method"]
	if attribute.Registry != "combined" || attribute.RegistryVersion != "1.2.3" || attribute.DataType != "enum" {
		t.Fatalf("attribute identity or type was not flattened: %+v", attribute)
	}
	if attribute.Source != "otel" || attribute.SourceSchemaURL != "https://opentelemetry.io/schemas/1.45.0" || attribute.SourceVersion != "1.45.0" {
		t.Fatalf("attribute provenance was not flattened: %+v", attribute)
	}
	group := byID["attribute_group/example.fields"]
	if len(group.AttributeKeys) != 1 || group.AttributeKeys[0] != "user.id" {
		t.Fatalf("attribute group references were not resolved: %+v", group.AttributeKeys)
	}
	span := byID["span/db.client"]
	if span.SpanKind != "client" || len(span.AttributeKeys) != 1 || span.AttributeKeys[0] != "http.request.method" {
		t.Fatalf("span fields were not flattened: %+v", span)
	}
	entity := byID["entity/service.instance"]
	if len(entity.IdentityKeys) != 1 || entity.IdentityKeys[0] != "user.id" || len(entity.DescriptionKeys) != 1 || len(entity.EntityTypes) != 1 {
		t.Fatalf("entity fields were not flattened: %+v", entity)
	}
	metric := byID["metric/http.server.request.duration"]
	if metric.Instrument != "histogram" || metric.Unit != "s" || !strings.Contains(metric.DefinitionJSON, `"instrument":"histogram"`) {
		t.Fatalf("metric fields were not preserved: %+v", metric)
	}
}

func TestLookupRowsAccumulateVersionsWithStableIDs(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.yaml")
	second := filepath.Join(dir, "second.yaml")
	if err := os.WriteFile(first, []byte(lookupFixture), 0644); err != nil {
		t.Fatal(err)
	}
	next := strings.Replace(lookupFixture, "/combined/1.2.3", "/combined/1.2.4", 1)
	if err := os.WriteFile(second, []byte(next), 0644); err != nil {
		t.Fatal(err)
	}
	rows, err := lookupRows([]string{first, first, second}, "", "unused")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 14 {
		t.Fatalf("got %d rows for two versions, want 14", len(rows))
	}
	ids := make(map[string]bool)
	versions := make(map[string]bool)
	for _, row := range rows {
		if row.DocumentID == "" || ids[row.DocumentID] {
			t.Fatalf("empty or duplicate document ID %q", row.DocumentID)
		}
		ids[row.DocumentID] = true
		versions[row.RegistryVersion] = true
	}
	if !versions["1.2.3"] || !versions["1.2.4"] {
		t.Fatalf("missing registry versions: %v", versions)
	}
	repeated, err := lookupRows([]string{first, second}, "", "unused")
	if err != nil {
		t.Fatal(err)
	}
	for i := range rows {
		if rows[i].DocumentID != repeated[i].DocumentID {
			t.Fatalf("document ID changed at row %d", i)
		}
	}
}

func TestIndexLookupRows(t *testing.T) {
	const index = "semantic_conventions"
	var bulkDocuments int
	created := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodHead && request.URL.Path == "/"+index:
			if !created {
				http.Error(w, "missing", http.StatusNotFound)
				return
			}
		case request.Method == http.MethodPut && request.URL.Path == "/"+index:
			var definition struct {
				Settings map[string]any `json:"settings"`
			}
			if err := json.NewDecoder(request.Body).Decode(&definition); err != nil {
				t.Error(err)
			}
			if definition.Settings["index.mode"] != "lookup" {
				t.Errorf("index mode = %v, want lookup", definition.Settings["index.mode"])
			}
			if _, exists := definition.Settings["index.number_of_shards"]; exists {
				t.Error("create request must not set index.number_of_shards in serverless mode")
			}
			created = true
			fmt.Fprint(w, `{"acknowledged":true}`)
		case request.Method == http.MethodPost && request.URL.Path == "/_bulk":
			if request.Header.Get("Content-Type") != "application/x-ndjson" {
				t.Errorf("bulk content type = %q", request.Header.Get("Content-Type"))
			}
			data, err := io.ReadAll(request.Body)
			if err != nil {
				t.Error(err)
			}
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			for _, line := range lines {
				var value map[string]any
				if err := json.Unmarshal([]byte(line), &value); err != nil {
					t.Errorf("invalid bulk JSON line: %v", err)
				}
			}
			bulkDocuments += len(lines) / 2
			fmt.Fprint(w, `{"errors":false,"items":[]}`)
		case request.Method == http.MethodPost && request.URL.Path == "/"+index+"/_refresh":
			fmt.Fprint(w, `{"_shards":{"successful":1}}`)
		default:
			t.Errorf("unexpected request: %s %s", request.Method, request.URL.String())
			http.Error(w, "unexpected", http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	client := &elasticsearchClient{baseURL: server.URL, client: server.Client()}
	rows, err := flattenResolvedRegistry([]byte(lookupFixture))
	if err != nil {
		t.Fatal(err)
	}
	for index := range rows {
		rows[index].DocumentID = fmt.Sprintf("doc-%d", index)
	}
	if err := client.indexLookupRows(index, rows); err != nil {
		t.Fatal(err)
	}
	if !created || bulkDocuments != len(rows) {
		t.Fatalf("index was not populated: created=%t documents=%d, want %d", created, bulkDocuments, len(rows))
	}
}

func TestRejectExistingNonLookupIndex(t *testing.T) {
	const index = "semantic_conventions"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case request.Method == http.MethodGet:
			fmt.Fprintf(w, `{"%s":{"settings":{"index.mode":"standard"}}}`, index)
		default:
			t.Errorf("unexpected request: %s %s", request.Method, request.URL.String())
			http.Error(w, "unexpected", http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	client := &elasticsearchClient{baseURL: server.URL, client: server.Client()}
	err := client.indexLookupRows(index, nil)
	if err == nil || !strings.Contains(err.Error(), "not a lookup index") {
		t.Fatalf("expected lookup mode error, got %v", err)
	}
}

func TestNewElasticsearchClientInsecureTLS(t *testing.T) {
	t.Setenv("ELASTICSEARCH_API_KEY", "")
	t.Setenv("ELASTICSEARCH_USERNAME", "")
	t.Setenv("ELASTICSEARCH_PASSWORD", "")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{}`)
	}))
	defer server.Close()

	verified, err := newElasticsearchClient(server.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := verified.request(http.MethodGet, "/", nil); err == nil {
		t.Fatal("TLS verification unexpectedly succeeded")
	}

	insecure, err := newElasticsearchClient(server.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := insecure.request(http.MethodGet, "/", nil); err != nil {
		t.Fatalf("request with explicitly disabled verification failed: %v", err)
	}
}

func TestEnvironmentBool(t *testing.T) {
	t.Setenv("ELASTICSEARCH_INSECURE_SKIP_VERIFY", "true")
	enabled, err := environmentBool("ELASTICSEARCH_INSECURE_SKIP_VERIFY")
	if err != nil || !enabled {
		t.Fatalf("environmentBool() = %t, %v", enabled, err)
	}
	t.Setenv("ELASTICSEARCH_INSECURE_SKIP_VERIFY", "sometimes")
	_, err = environmentBool("ELASTICSEARCH_INSECURE_SKIP_VERIFY")
	if err == nil || !strings.Contains(err.Error(), "expected a boolean") {
		t.Fatalf("expected invalid boolean error, got %v", err)
	}
}

func TestLookupIndexExists(t *testing.T) {
	tests := []struct {
		name        string
		headStatus  int
		settings    string
		exists      bool
		errorSubstr string
	}{
		{name: "missing", headStatus: http.StatusNotFound},
		{name: "lookup", headStatus: http.StatusOK, settings: `{"test":{"settings":{"index.mode":"lookup"}}}`, exists: true},
		{name: "non-lookup", headStatus: http.StatusOK, settings: `{"test":{"settings":{"index.mode":"standard"}}}`, errorSubstr: "not a lookup index"},
		{name: "missing mode", headStatus: http.StatusOK, settings: `{"test":{"settings":{}}}`, errorSubstr: "not a lookup index"},
		{name: "malformed settings", headStatus: http.StatusOK, settings: `{`, errorSubstr: "parse lookup index"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodHead && r.URL.Path == "/test" {
					w.WriteHeader(tt.headStatus)
					return
				}
				if r.Method == http.MethodGet && r.URL.Path == "/test/_settings" && r.URL.Query().Get("flat_settings") == "true" {
					_, _ = w.Write([]byte(tt.settings))
					return
				}
				t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
				w.WriteHeader(http.StatusBadRequest)
			}))
			defer server.Close()
			client := &elasticsearchClient{baseURL: server.URL, client: server.Client()}
			exists, err := client.lookupIndexExists("test")
			if exists != tt.exists || (tt.errorSubstr == "" && err != nil) || (tt.errorSubstr != "" && (err == nil || !strings.Contains(err.Error(), tt.errorSubstr))) {
				t.Fatalf("lookupIndexExists() = %v, %v", exists, err)
			}
		})
	}
}
