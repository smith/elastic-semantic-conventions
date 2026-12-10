package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testECSSHA = "275f65aabcd2c9ffbb6d6fd47b4e8f60d3145662"
	testAPMSHA = "a5b34163363bcef1f0466eba54726d8f2e6b5240"
)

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
		"TARGET_TAG=9.6.0+apm1.23.0",
		"ECS_SHA="+testECSSHA,
		"APM_SHA="+testAPMSHA,
		"ECS_VERSION=9.6.0",
		"APM_VERSION=1.23.0",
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
	if err != nil || !strings.Contains(output, "tag=9.10.0+apm1.23.0\n") {
		t.Fatalf("latest tags: %v\n%s\n%s", err, output, logs)
	}
	output, logs, err = runReleaseScript(t, "discover.sh", "exit 1\n", nil)
	if err == nil || strings.Contains(output, "tag=") {
		t.Fatalf("failed API was accepted: %v\n%s\n%s", err, output, logs)
	}
}

func TestInspectRelease(t *testing.T) {
	body := "ECS commit: " + testECSSHA + "\nAPM commit: " + testAPMSHA
	assetNames := []map[string]string{
		{"name": "resolved.yaml"}, {"name": "manifest.yaml"},
		{"name": "elastic.yaml"}, {"name": "definition-manifest.yaml"},
	}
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
		{"orphan tag", "", "refs/tags/9.6.0+apm1.23.0", "", "", true},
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
	body := "ECS commit: " + testECSSHA + "\nAPM commit: " + testAPMSHA
	release := func(draft bool) string {
		t.Helper()
		data, err := json.Marshal(map[string]any{
			"isDraft": draft, "body": body, "assets": []map[string]string{
				{"name": "resolved.yaml"}, {"name": "manifest.yaml"},
				{"name": "elastic.yaml"}, {"name": "definition-manifest.yaml"},
			},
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
