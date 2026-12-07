package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRewriteIndexHint(t *testing.T) {
	const hint = "hint: run 'mdhop build' to create or update the index. Reuse the same values for any --vault, --db, and --config flags you specified.\n"
	cases := []struct {
		name     string
		run      func([]string) error
		args     []string
		source   string
		dryRun   bool
		wantHint string
	}{
		{"convert", runConvert, []string{"--to", "wikilink"}, "[Target](sub/Target.md)\n", true, hint},
		{"repair", runRepair, nil, "[[old/Target]]\n", true, hint},
		{"simplify", runSimplify, nil, "[[sub/Target]]\n", true, hint},
		{"disambiguate scan", runDisambiguate, []string{"--name", "Target", "--scan"}, "[[Target]]\n", false, hint},
		{"disambiguate indexed", runDisambiguate, []string{"--name", "Target"}, "[[Target]]\n", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			vault := filepath.Join(root, "vault files")
			db := filepath.Join(root, "selected index.sqlite")
			config := filepath.Join(root, "selected config.toml")
			if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			for path, content := range map[string]string{
				filepath.Join(vault, "sub", "Target.md"): "# Target\n",
				filepath.Join(vault, "Source.md"):        tc.source,
				config:                                   "[build]\nexclude_paths = ['Excluded.md']\n",
			} {
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			locations := []string{"--vault", vault, "--db", db, "--config", config, "--format", "json"}
			captureStdout(t, func() error { return runBuild(locations) })
			args := append(locations, tc.args...)

			check := func(t *testing.T, args []string, wantRewrites int, wantStderr string) {
				var stderr string
				stdout := captureStdout(t, func() error {
					stderr = captureStderr(t, func() error { return tc.run(args) })
					return nil
				})
				if stderr != wantStderr {
					t.Errorf("stderr = %q, want %q", stderr, wantStderr)
				}
				var result struct {
					Rewritten []json.RawMessage `json:"rewritten"`
				}
				if err := json.Unmarshal([]byte(stdout), &result); err != nil {
					t.Fatalf("stdout is not a JSON result: %v\n%s", err, stdout)
				}
				if result.Rewritten == nil || len(result.Rewritten) != wantRewrites {
					t.Errorf("want rewritten array with %d entries, got %s", wantRewrites, stdout)
				}
			}
			if tc.dryRun {
				t.Run("dry-run", func(t *testing.T) {
					check(t, append(args, "--dry-run"), 1, "")
				})
			}
			t.Run("applied", func(t *testing.T) { check(t, args, 1, tc.wantHint) })
			t.Run("no-op", func(t *testing.T) { check(t, args, 0, "") })
		})
	}
}
