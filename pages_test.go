package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStagePagesPreview(t *testing.T) {
	script, err := filepath.Abs(filepath.Join(".github", "scripts", "stage-pages.sh"))
	if err != nil {
		t.Fatal(err)
	}
	stylesheet, err := os.ReadFile(filepath.Join("templates", "registry", "html", "style.css.j2"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, releases, version string
		fail                    bool
	}{
		{"preview", "", "0.1.0", false},
		{"published release", "0.1.0", "0.1.0", true},
		{"invalid version", "", "../outside", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/usr/bin/env bash\nprintf '%s' \"$MOCK_RELEASES\"\n"), 0755); err != nil {
				t.Fatal(err)
			}
			styleDir := filepath.Join(dir, "templates", "registry", "html")
			if err := os.MkdirAll(styleDir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(styleDir, "style.css.j2"), stylesheet, 0644); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"ecs", "apm", "combined", "otel-export"} {
				path := filepath.Join(dir, "build", "docs", name)
				if err := os.MkdirAll(path, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(path, "index.html"), []byte("preview "+name), 0644); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("bash", script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"GITHUB_REPOSITORY=example/repo", "PAGES_MODE=preview", "TARGET_TAG="+tc.version, "MOCK_RELEASES="+tc.releases)
			output, err := cmd.CombinedOutput()
			if (err != nil) != tc.fail {
				t.Fatalf("stage preview: %v\n%s", err, output)
			}
			if tc.fail {
				return
			}
			index, err := os.ReadFile(filepath.Join(dir, "build", "pages", "index.html"))
			if err != nil || !strings.Contains(string(index), "Unreleased preview") ||
				strings.Contains(string(index), `href="schemas/`) {
				t.Fatalf("unexpected preview index: %v\n%s", err, index)
			}
			for _, name := range []string{"ecs", "apm", "combined", "otel-export"} {
				page, err := os.ReadFile(filepath.Join(dir, "build", "pages", "docs", tc.version, name, "index.html"))
				if err != nil || string(page) != "preview "+name {
					t.Fatalf("missing %s preview: %v", name, err)
				}
			}
		})
	}
}
