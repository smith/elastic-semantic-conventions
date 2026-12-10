package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testECSSHA  = "275f65aabcd2c9ffbb6d6fd47b4e8f60d3145662"
	testAPMSHA  = "a5b34163363bcef1f0466eba54726d8f2e6b5240"
	testOTELSHA = "fb30ca17193b551473b1f43c315482918ab6987c"
)

func releaseAssets() []map[string]string {
	var assets []map[string]string
	for _, name := range []string{"ecs", "apm", "combined", "otel-export"} {
		for _, suffix := range []string{".yaml", "-definition-manifest.yaml", "-manifest.yaml", "-resolved.yaml", "-docs.html"} {
			assets = append(assets, map[string]string{"name": name + suffix})
		}
	}
	return append(assets, map[string]string{"name": "otel-manifest.yaml"}, map[string]string{"name": "otel-resolved.yaml"})
}

func runReleaseScript(t *testing.T, script, mock string, env map[string]string) (string, string, error) {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is required for release workflow tests")
	}
	dir := t.TempDir()
	outputFile := filepath.Join(dir, "output")
	logFile := filepath.Join(dir, "gh.log")
	if err := os.WriteFile(outputFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/usr/bin/env bash\nset -eu\n"+mock), 0755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", filepath.Join(".github", "scripts", script))
	cmd.Env = append(os.Environ(),
		"PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GITHUB_OUTPUT="+outputFile,
		"GITHUB_REPOSITORY=example/repo",
		"GITHUB_SHA="+testECSSHA,
		"TARGET_TAG=0.1.0",
		"ECS_SHA="+testECSSHA,
		"APM_SHA="+testAPMSHA,
		"ECS_VERSION=9.6.0",
		"APM_VERSION=1.23.0",
		"ECS_OTEL_VERSION=1.44.0",
		"OTEL_VERSION=1.45.0",
		"OTEL_SHA="+testOTELSHA,
		"GH_LOG="+logFile,
	)
	for key, value := range env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	combined, err := cmd.CombinedOutput()
	output, readErr := os.ReadFile(outputFile)
	if readErr != nil {
		t.Fatal(readErr)
	}
	log, readErr := os.ReadFile(logFile)
	if readErr != nil && !os.IsNotExist(readErr) {
		t.Fatal(readErr)
	}
	return string(output), string(combined) + string(log), err
}

func TestDiscoverLatestStableTags(t *testing.T) {
	mock := `
if [[ "$*" == *"elastic/ecs/tags"* ]]; then
  printf 'v9.6.0\t%s\nv9.10.0\t%s\n' "$ECS_SHA" "$ECS_SHA"
elif [[ "$*" == *"elastic/apm-data/tags"* ]]; then
  printf 'v1.9.0\t%s\nv1.23.0\t%s\n' "$APM_SHA" "$APM_SHA"
else
  exit 1
fi
`
	output, logs, err := runReleaseScript(t, "discover.sh", mock, nil)
	if err != nil || !strings.Contains(output, "ecs_version=9.10.0\n") || !strings.Contains(output, "apm_version=1.23.0\n") {
		t.Fatalf("latest tags: %v\n%s\n%s", err, output, logs)
	}
	output, logs, err = runReleaseScript(t, "discover.sh", "exit 1\n", nil)
	if err == nil || strings.Contains(output, "tag=") {
		t.Fatalf("failed API was accepted: %v\n%s\n%s", err, output, logs)
	}
}

func TestInspectRelease(t *testing.T) {
	body := "ECS commit: " + testECSSHA + "\nAPM commit: " + testAPMSHA + "\nOTel commit: " + testOTELSHA
	assetNames := releaseAssets()
	jsonRelease := func(draft bool, body string, assets []map[string]string) string {
		t.Helper()
		data, err := json.Marshal(map[string]any{"draft": draft, "body": body, "assets": assets})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	mock := `
case "$*" in
  *"/releases?"*) printf '%s' "${MOCK_RELEASE:-}" ;;
  *"/git/matching-refs/"*) printf '%s' "${MOCK_REFS:-}" ;;
  *"/git/ref/tags/"*) printf '%s' "${MOCK_REF:-}" ;;
  *) exit 1 ;;
esac
`
	for _, tc := range []struct {
		name, release, refs, ref, want string
		fail                           bool
	}{
		{"new", "", "", "", "state=new", false},
		{"orphan tag", "", "refs/tags/0.1.0", "", "", true},
		{"published", jsonRelease(false, body, assetNames), "", "", "state=published", false},
		{"missing asset", jsonRelease(false, body, assetNames[:3]), "", "", "", true},
		{"changed source", jsonRelease(false, "different", assetNames), "", "", "", true},
		{"draft", jsonRelease(true, body, nil), "", testECSSHA, "state=draft", false},
		{"invalid draft tag", jsonRelease(true, body, nil), "", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output, logs, err := runReleaseScript(t, "inspect-release.sh", mock, map[string]string{
				"MOCK_RELEASE": tc.release, "MOCK_REFS": tc.refs, "MOCK_REF": tc.ref,
			})
			if (err != nil) != tc.fail || (!tc.fail && !strings.Contains(output, tc.want)) {
				t.Fatalf("unexpected result: %v\n%s\n%s", err, output, logs)
			}
		})
	}
}

func TestPublishOnlyMatchingDraft(t *testing.T) {
	mock := `
echo "$*" >> "$GH_LOG"
case "$*" in
  *"release view"*) printf '%s' "$MOCK_RELEASE" ;;
  *) ;;
esac
`
	body := "ECS commit: " + testECSSHA + "\nAPM commit: " + testAPMSHA + "\nOTel commit: " + testOTELSHA
	release := func(draft bool) string {
		t.Helper()
		data, err := json.Marshal(map[string]any{
			"isDraft": draft, "body": body, "assets": releaseAssets(),
		})
		if err != nil {
			t.Fatal(err)
		}

		return string(data)
	}
	for _, tc := range []struct {
		name, state string
		draft       bool
		fail        bool
	}{
		{"new", "new", true, false},
		{"resume draft", "draft", true, false},
		{"published", "draft", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, logs, err := runReleaseScript(t, "publish-release.sh", mock, map[string]string{
				"RELEASE_STATE": tc.state, "MOCK_RELEASE": release(tc.draft),
			})
			if (err != nil) != tc.fail {
				t.Fatalf("unexpected result: %v\n%s", err, logs)
			}
			if strings.Contains(logs, "release upload") == tc.fail {
				t.Fatalf("unexpected upload behavior:\n%s", logs)
			}
			if strings.Contains(logs, "release create") != (tc.state == "new") {
				t.Fatalf("unexpected creation behavior:\n%s", logs)
			}
		})
	}
}

func TestStagePagesPreservesReleases(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is required for release workflow tests")
	}

	script, err := filepath.Abs(filepath.Join(".github", "scripts", "stage-pages.sh"))
	if err != nil {
		t.Fatal(err)
	}
	stylesheet, err := os.ReadFile(filepath.Join("templates", "registry", "html", "style.css.j2"))
	if err != nil {
		t.Fatal(err)
	}
	assets, err := json.Marshal(map[string]any{"assets": releaseAssets()})
	if err != nil {
		t.Fatal(err)
	}
	mock := `#!/usr/bin/env bash
set -eu
case "$1 $2" in
  "api --paginate") printf '0.2.0\n0.1.0\n' ;;
  "release view")
    if [[ "$3" == 0.1.0 && "${MISSING:-}" == yes ]]; then
      printf '{"assets":[]}'
    else
      printf '%s' "$MOCK_ASSETS"
    fi ;;
  "release download")
    version=$3
    while [[ $# -gt 0 ]]; do
      if [[ "$1" == --dir ]]; then dir=$2; break; fi
      shift
    done
    for name in ecs apm combined otel-export; do
      base=$SCHEMA_BASE
      if [[ "$version" == 0.1.0 ]]; then base=https://old.github.io/repo/schemas; fi
      printf 'file_format: manifest/2.0\nschema_url: %s/%s/%s\nresolved_registry_uri: %s-resolved.yaml\n' "$base" "$name" "$version" "$name" > "$dir/$name-manifest.yaml"
      printf 'documentation %s %s\n' "$name" "$version" > "$dir/$name-docs.html"
    done ;;
  *) exit 1 ;;
esac
`
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprintf("missing-old-assets-%t", missing), func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(mock), 0755); err != nil {
				t.Fatal(err)
			}
			styleDir := filepath.Join(dir, "templates", "registry", "html")
			if err := os.MkdirAll(styleDir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(styleDir, "style.css.j2"), stylesheet, 0644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"GITHUB_REPOSITORY=example/repo", "TARGET_TAG=0.2.0",
				"SCHEMA_BASE=https://example.github.io/repo/schemas", "MOCK_ASSETS="+string(assets))
			if missing {
				cmd.Env = append(cmd.Env, "MISSING=yes")
			}
			output, err := cmd.CombinedOutput()
			if missing {
				if err == nil || !strings.Contains(string(output), "missing Pages assets") {
					t.Fatalf("missing release assets accepted: %v\n%s", err, output)
				}
				return
			}
			if err != nil {
				t.Fatalf("stage Pages: %v\n%s", err, output)
			}
			theme, err := os.ReadFile(filepath.Join(dir, "build", "pages", "assets", "site.css"))
			if err != nil || string(theme) != string(stylesheet) {
				t.Fatalf("missing shared Pages theme: %v", err)
			}
			index, err := os.ReadFile(filepath.Join(dir, "build", "pages", "index.html"))
			if err != nil || !strings.Contains(string(index), `href="docs/0.1.0/apm/"`) || !strings.Contains(string(index), `href="docs/0.2.0/combined/"`) ||
				!strings.Contains(string(index), `src="https://raw.githubusercontent.com/elastic/eui/`) {
				t.Fatalf("missing versioned registry links: %v\n%s", err, index)
			}
			for _, version := range []string{"0.1.0", "0.2.0"} {
				manifest, err := os.ReadFile(filepath.Join(dir, "build", "pages", "schemas", "apm", version))
				if err != nil || !strings.Contains(string(manifest), "https://github.com/example/repo/releases/download/"+version+"/apm-resolved.yaml") {
					t.Fatalf("incorrect %s manifest: %v\n%s", version, err, manifest)
				}
				if version == "0.1.0" && !strings.Contains(string(manifest), "schema_url: https://old.github.io/repo/schemas/apm/0.1.0") {
					t.Fatalf("old schema identity changed: %s", manifest)
				}
				doc, err := os.ReadFile(filepath.Join(dir, "build", "pages", "docs", version, "apm", "index.html"))
				if err != nil || !strings.Contains(string(doc), "documentation apm "+version) {
					t.Fatalf("missing %s documentation: %v\n%s", version, err, doc)
				}
			}
		})
	}
}
