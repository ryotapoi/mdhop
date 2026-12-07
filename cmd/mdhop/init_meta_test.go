package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/ryotapoi/mdhop/internal/core"
)

func TestRunInitMeta_ScanWithControlCharacter(t *testing.T) {
	vault := t.TempDir()
	const note = "---\nlabel: \"a\\rb\"\n---\n# Note\n"
	if err := os.WriteFile(filepath.Join(vault, "Note.md"), []byte(note), 0644); err != nil {
		t.Fatal(err)
	}
	args := []string{"--vault", vault, "--scan"}

	t.Run("stdout", func(t *testing.T) {
		out := captureStdout(t, func() error { return runInitMeta(args) })
		var config struct {
			Meta struct {
				Types map[string]string
			}
		}
		if err := toml.Unmarshal([]byte(out), &config); err != nil {
			t.Fatalf("parse stdout: %v\noutput: %q", err, out)
		}
		if got := config.Meta.Types["label"]; got != "string" {
			t.Errorf("label type = %q, want string", got)
		}
		if !strings.Contains(out, `# string (1 unique values: "a\rb")`) {
			t.Errorf("missing escaped candidate value in stdout: %q", out)
		}
	})

	t.Run("build after write", func(t *testing.T) {
		captureStderr(t, func() error { return runInitMeta(append(args, "--write")) })
		db := filepath.Join(t.TempDir(), "index.sqlite")
		if err := runBuild([]string{"--vault", vault, "--db", db}); err != nil {
			t.Fatalf("build with generated config: %v", err)
		}
	})
}

func TestRunInitMeta_WriteRejectsConfigSymlink(t *testing.T) {
	for _, tc := range []struct {
		name     string
		filename string
		contents string
	}{
		{name: "default", contents: "[meta.types]\ncreated = 'string'\n"},
		{name: "explicit with invalid TOML", filename: "selected\t\\file.toml", contents: "invalid = [\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := t.TempDir()
			target := filepath.Join(t.TempDir(), "shared.toml")
			if err := os.WriteFile(target, []byte(tc.contents), 0600); err != nil {
				t.Fatal(err)
			}
			configPath := filepath.Join(vault, "mdhop.toml")
			args := []string{"--vault", vault, "--preset", "--write"}
			if tc.filename != "" {
				configPath = filepath.Join(vault, tc.filename)
				args = append(args, "--config", configPath)
			}
			if err := os.Symlink(target, configPath); err != nil {
				t.Fatal(err)
			}

			err := runInitMeta(args)
			if err == nil || !strings.Contains(err.Error(), "is a symlink") || !strings.Contains(err.Error(), "--config to specify its target directly") {
				t.Errorf("expected symlink error with direct --config guidance, got %v", err)
			} else if got, quotedPath := formatCommandError("init-meta", err), fmt.Sprintf("%q", configPath); !strings.Contains(got, quotedPath) {
				t.Errorf("diagnostic = %q, want quoted path %s", got, quotedPath)
			}
			if got, err := os.Readlink(configPath); err != nil || got != target {
				t.Errorf("symlink target = %q, %v; want %q", got, err, target)
			}
			if got := readCLIFile(t, target); got != tc.contents {
				t.Errorf("target contents = %q, want %q", got, tc.contents)
			}
		})
	}
}

func TestRunInitMeta_WritePreservesLegacyTemp(t *testing.T) {
	for _, symlink := range []bool{false, true} {
		name := "file"
		if symlink {
			name = "symlink"
		}
		t.Run(name, func(t *testing.T) {
			vault := t.TempDir()
			legacy := filepath.Join(vault, "mdhop.toml.tmp")
			const contents = "unrelated file\n"
			if symlink {
				target := filepath.Join(t.TempDir(), "target")
				if err := os.WriteFile(target, []byte(contents), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, legacy); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(legacy, []byte(contents), 0644); err != nil {
				t.Fatal(err)
			}
			before, err := os.Lstat(legacy)
			if err != nil {
				t.Fatal(err)
			}
			captureStderr(t, func() error {
				return runInitMeta([]string{"--vault", vault, "--preset", "--no-comment", "--write"})
			})
			after, err := os.Lstat(legacy)
			if err != nil || !os.SameFile(before, after) {
				t.Fatalf("legacy temp was replaced or removed: %v", err)
			}
			if got := readCLIFile(t, legacy); got != contents {
				t.Fatalf("legacy temp contents = %q, want %q", got, contents)
			}
			if symlink && after.Mode()&os.ModeSymlink == 0 {
				t.Fatal("legacy temp is no longer a symlink")
			}
			if got := readCLIFile(t, filepath.Join(vault, "mdhop.toml")); !strings.Contains(got, "created = 'date'") {
				t.Fatalf("missing completed config: %s", got)
			}
			assertNoInitMetaTemps(t, vault)
		})
	}
}

func TestRunInitMeta_WriteConcurrent(t *testing.T) {
	vault := t.TempDir()
	// Both options have complete, distinct expected results. Every writer may
	// read either published result, but must publish one whole candidate.
	var candidates []string
	for _, noComment := range []bool{false, true} {
		result, err := core.InitMeta(vault, core.InitMetaOptions{Preset: true, NoComment: noComment})
		if err != nil {
			t.Fatal(err)
		}
		candidates = append(candidates, result.TOML)
	}
	const writers = 16
	start := make(chan struct{})
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		args := []string{"--vault", vault, "--preset", "--write"}
		if i%2 == 0 {
			args = append(args, "--no-comment")
		}
		go func() {
			<-start
			errs <- runInitMeta(args)
		}()
	}
	close(start)
	for i := 0; i < writers; i++ {
		if err := <-errs; err != nil {
			t.Errorf("concurrent write: %v", err)
		}
	}
	got := readCLIFile(t, filepath.Join(vault, "mdhop.toml"))
	if got != candidates[0] && got != candidates[1] {
		t.Fatalf("final config is not a complete candidate:\n%s", got)
	}
	assertNoInitMetaTemps(t, vault)
}

func assertNoInitMetaTemps(t *testing.T, vault string) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(vault, "mdhop.toml.tmp-*"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("owned temp files remain: %v (glob error: %v)", matches, err)
	}
}

func TestRunInitMetaPreservesLegacyAndInvalidConfig(t *testing.T) {
	vault := t.TempDir()
	legacy := filepath.Join(vault, "mdhop.yaml")
	const old = "meta:\n  types:\n    created: string\n"
	if err := os.WriteFile(legacy, []byte(old), 0644); err != nil {
		t.Fatal(err)
	}
	captureStderr(t, func() error { return runInitMeta([]string{"--vault", vault, "--preset", "--write"}) })
	if got := readCLIFile(t, legacy); got != old {
		t.Fatal("legacy YAML changed")
	}
	cfg, err := core.LoadConfig(vault)
	if err != nil || cfg.Meta.Types["created"].Name != core.MetaTypeDate {
		t.Fatalf("legacy config was used: %+v, %v", cfg, err)
	}
	path := filepath.Join(vault, "mdhop.toml")
	const invalid = "[meta.types]\ncreated = [\n"
	if err := os.WriteFile(path, []byte(invalid), 0644); err != nil {
		t.Fatal(err)
	}
	if err := runInitMeta([]string{"--vault", vault, "--preset", "--write"}); err == nil {
		t.Fatal("expected parse error")
	}
	if got := readCLIFile(t, path); got != invalid {
		t.Fatal("invalid TOML changed")
	}
	if got := readCLIFile(t, legacy); got != old {
		t.Fatal("legacy YAML changed on failure")
	}
	assertNoInitMetaTemps(t, vault)
}

func TestRunInitMeta_WritePreservesPermissions(t *testing.T) {
	const mode os.FileMode = 0640
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprintf("explicit=%t", explicit), func(t *testing.T) {
			vault := t.TempDir()
			path := filepath.Join(vault, "mdhop.toml")
			args := []string{"--vault", vault, "--preset", "--write"}
			if explicit {
				path = filepath.Join(t.TempDir(), "private.toml")
				args = append(args, "--config", path)
			}
			const original = "[meta.types]\ncreated = 'string'\n"
			if err := os.WriteFile(path, []byte(original), mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
			captureStderr(t, func() error { return runInitMeta(args) })
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != mode {
				t.Fatalf("permissions = %o, want %o", got, mode)
			}
			cfg, err := core.LoadConfig(vault, core.Locations{ConfigPath: path})
			if err != nil || cfg.Meta.Types["created"].Name != core.MetaTypeString || cfg.Meta.Types["updated"].Name != core.MetaTypeDate {
				t.Fatalf("generated types: %+v, %v", cfg, err)
			}
			temps, err := filepath.Glob(path + ".tmp-*")
			if err != nil || len(temps) != 0 {
				t.Fatalf("owned temp files remain: %v (glob error: %v)", temps, err)
			}
		})
	}
}
