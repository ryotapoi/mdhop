package core

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestIndexWriterLock(t *testing.T) {
	vault := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "new-cache"))
	writeStatusFile(t, vault, "A.md", "A\n")
	dbPath, err := resolveDBPath(vault)
	if err != nil {
		t.Fatal(err)
	}
	assertPathAbsent(t, filepath.Dir(string(dbPath)))
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	lockPath := dbPath + indexLockSuffix
	original, err := os.Stat(string(lockPath))
	if err != nil {
		t.Fatal(err)
	}

	mutation, err := holdMutationWriter(vault)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer mutation.Close()
		for _, writer := range []string{"build", "full", "migrate", "update", "delete", "add", "disambiguate", "set", "move", "move-dir", "move-template"} {
			var err error
			switch writer {
			case "build":
				_, err = Build(vault)
			case "full":
				_, err = BuildFull(vault)
			case "migrate":
				_, err = Migrate(vault)
			case "update":
				_, err = runMutationUpdate(t, vault, UpdateOptions{Files: []string{"A.md"}})
			case "delete":
				_, err = runMutationDelete(t, vault, DeleteOptions{Files: []string{"A.md"}, RemoveFiles: true})
			case "add":
				_, err = runMutationAdd(t, vault, AddOptions{Files: []string{"A.md"}})
			case "disambiguate":
				_, err = runMutationDisambiguate(t, vault, DisambiguateOptions{Name: "A"})
			case "set":
				_, err = runMutationSet(t, vault, SetOptions{File: "../A.md", Key: "status", Value: SetScalar("ready")})
			case "move":
				_, err = runMutationMove(t, vault, MoveOptions{From: "A.md", To: "B.md"})
			case "move-dir":
				_, err = runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "old", ToDir: "new"})
			case "move-template":
				_, err = runMutationMoveTemplate(t, vault, MoveTemplateOptions{From: "A.md", Template: "new/{basename}"})
			}
			if !errors.Is(err, ErrIndexLocked) || !strings.Contains(err.Error(), string(lockPath)) {
				t.Errorf("%s error = %v, want ErrIndexLocked with %s", writer, err, lockPath)
			}
		}
	}()
	if _, err := runMutationSet(t, vault, SetOptions{File: "A.md", Key: "status", Value: SetScalar("ready")}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(string(lockPath)); err != nil || !os.SameFile(original, info) {
		t.Fatalf("lock file replaced or removed: %v", err)
	}
}

func TestBuildRejectsIndexLockSymlink(t *testing.T) {
	for _, targetExists := range []bool{true, false} {
		t.Run(fmt.Sprintf("target-exists=%t", targetExists), func(t *testing.T) {
			vault := t.TempDir()
			location := Locations{DBPath: filepath.Join(vault, "notes.sqlite")}
			lockPath := location.DBPath + indexLockSuffix
			const note = "A.md"
			const content = "existing note\n"
			if targetExists {
				writeStatusFile(t, vault, note, content)
			}
			if err := os.Symlink(note, lockPath); err != nil {
				t.Fatal(err)
			}
			if _, err := Build(vault, location); err == nil {
				t.Fatal("build accepted a symlink at the lock path")
			}
			assertPathAbsent(t, location.DBPath)
			if target, err := os.Readlink(lockPath); err != nil || target != note {
				t.Fatalf("lock symlink changed: %q, %v", target, err)
			}
			notePath := filepath.Join(vault, note)
			if targetExists {
				if got := mustReadFile(t, notePath); string(got) != content {
					t.Fatalf("lock target changed: %q", got)
				}
			} else {
				assertPathAbsent(t, notePath)
			}
		})
	}
}

func TestIndexLockDoesNotCreateExplicitConfig(t *testing.T) {
	vault := t.TempDir()
	writeStatusFile(t, vault, "A.md", "A\n")
	location := Locations{DBPath: filepath.Join(vault, "notes.sqlite")}
	lockPath := location.DBPath + indexLockSuffix
	location.ConfigPath = strings.Join([]string{vault, ".", filepath.Base(lockPath)}, string(os.PathSeparator))
	for range 2 {
		if _, err := Build(vault, location); err == nil || !strings.Contains(err.Error(), "configuration file conflicts with the index lock") {
			t.Errorf("build configuration collision: %v", err)
		}
		if mutation, err := holdMutationWriter(vault, location); err == nil {
			mutation.Close()
			t.Error("mutation accepted a lock file as the explicit configuration")
		} else if !strings.Contains(err.Error(), "configuration file conflicts with the index lock") {
			t.Errorf("mutation configuration collision: %v", err)
		}
		assertPathAbsent(t, lockPath)
		assertPathAbsent(t, location.DBPath)
	}
}

func TestIndexLockDoesNotCreateDefaultConfig(t *testing.T) {
	for _, full := range []bool{false, true} {
		t.Run(fmt.Sprintf("full=%t", full), func(t *testing.T) {
			vault := t.TempDir()
			writeStatusFile(t, vault, "Note.md", "Note\n")
			location := Locations{DBPath: filepath.Join(vault, "notes.sqlite")}
			lockPath := location.DBPath + indexLockSuffix
			if err := os.Symlink(filepath.Base(lockPath), filepath.Join(vault, "mdhop.toml")); err != nil {
				t.Fatal(err)
			}
			if _, err := BuildWithRecovery(vault, full, nil, location); err == nil {
				t.Error("build used a lock file as the default configuration")
			}
			assertPathAbsent(t, lockPath)
			assertPathAbsent(t, location.DBPath)
		})
	}
}

func TestSameConfigAndLockPathStillReportsActiveWriter(t *testing.T) {
	vault := t.TempDir()
	location := Locations{DBPath: filepath.Join(vault, "notes.sqlite")}
	mutation, err := holdMutationWriter(vault, location)
	if err != nil {
		t.Fatal(err)
	}
	defer mutation.Close()

	location.ConfigPath = location.DBPath + indexLockSuffix
	if _, err := BuildFull(vault, location); !errors.Is(err, ErrIndexLocked) {
		t.Fatalf("got %v, want ErrIndexLocked", err)
	}
	if err := os.Symlink(filepath.Base(location.ConfigPath), filepath.Join(vault, "mdhop.toml")); err != nil {
		t.Fatal(err)
	}
	location.ConfigPath = ""
	if _, err := BuildFull(vault, location); !errors.Is(err, ErrIndexLocked) {
		t.Fatalf("build with default config: got %v, want ErrIndexLocked", err)
	}
	assertPathAbsent(t, location.DBPath)
}

func TestAddRejectsSelectedIndexResources(t *testing.T) {
	for _, suffix := range []string{"", "-journal", "-wal", "-shm", ".tmp-foreign", indexLockSuffix} {
		t.Run(suffix, func(t *testing.T) {
			vault := t.TempDir()
			for _, dir := range []string{"generated", "existing", "new"} {
				if err := os.Mkdir(filepath.Join(vault, dir), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write := func(path, text string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(vault, path), []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write("existing/A.md", "A\n")
			write("Ref.md", "[[A]]\n")
			location := Locations{DBPath: filepath.Join(vault, "generated/index.sqlite")}
			if _, err := Build(vault, location); err != nil {
				t.Fatal(err)
			}
			write("new/A.md", "new\n")
			resource := "generated/index.sqlite" + suffix
			if suffix != "" {
				write(resource, "auxiliary")
			}
			before, err := os.ReadFile(location.DBPath)
			if err != nil {
				t.Fatal(err)
			}
			_, err = runMutationAdd(t, vault, AddOptions{Files: []string{"new/A.md", resource}, AutoDisambiguate: true}, location)
			if err == nil || !strings.Contains(err.Error(), "selected index resource") {
				t.Fatalf("add error = %v", err)
			}
			after, err := os.ReadFile(location.DBPath)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("DB changed: %v", err)
			}
			ref, err := os.ReadFile(filepath.Join(vault, "Ref.md"))
			if err != nil || string(ref) != "[[A]]\n" {
				t.Fatalf("reference rewritten: %q, %v", ref, err)
			}
			// Other SQLite files are rejected as non-Markdown, not as selected index resources.
			write("other.sqlite", "ordinary file\n")
			if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{"other.sqlite"}}, location); err == nil || !strings.Contains(err.Error(), "Markdown note (.md)") {
				t.Fatalf("non-Markdown add error = %v", err)
			}
		})
	}
}

func TestAddRejectsSelectedIndexResourcesWithAlternateSpelling(t *testing.T) {
	vault := t.TempDir()
	writeStatusFile(t, vault, "A.md", "A\n")
	location := Locations{DBPath: filepath.Join(vault, "index.md")}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	const alternate = "INDEX.md"
	requireSameIndexEntry(t, location.DBPath, filepath.Join(vault, alternate))
	before := mustReadFile(t, location.DBPath)
	if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{alternate}}, location); err == nil || !strings.Contains(err.Error(), "selected index resource") {
		t.Fatalf("add error = %v, want selected index resource rejection", err)
	}
	if after := mustReadFile(t, location.DBPath); !bytes.Equal(before, after) {
		t.Fatal("selected DB changed")
	}
}

func TestRegisteredIndexResourcesRejectMutation(t *testing.T) {
	operations := []string{"delete file", "delete directory", "move file", "move directory", "template file", "template directory", "plan file", "plan directory"}
	for _, kind := range []string{"note", "asset", "auxiliary note", "auxiliary asset", "lock asset"} {
		for _, operation := range operations {
			if strings.Contains(kind, "asset") && (strings.HasPrefix(operation, "template") || strings.HasPrefix(operation, "plan")) {
				continue
			}
			t.Run(kind+"/"+operation, func(t *testing.T) {
				vault := t.TempDir()
				if err := os.Mkdir(filepath.Join(vault, "generated"), 0700); err != nil {
					t.Fatal(err)
				}
				for name, content := range map[string]string{"A.md": "ordinary note\n", "asset.txt": "ordinary asset"} {
					if err := os.WriteFile(filepath.Join(vault, "generated", name), []byte(content), 0600); err != nil {
						t.Fatal(err)
					}
				}
				location := Locations{DBPath: filepath.Join(vault, "generated/index.sqlite")}
				if _, err := Build(vault, location); err != nil {
					t.Fatal(err)
				}
				resource := "generated/index.sqlite"
				if strings.HasPrefix(kind, "auxiliary") {
					resource += ".tmp-foreign"
					if err := os.WriteFile(filepath.Join(vault, resource), []byte("foreign build"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if kind == "lock asset" {
					resource += indexLockSuffix
				}
				// Model legacy registration directly; Add must never allow this fixture.
				db, err := openDBChecked(vault, location)
				if err != nil {
					t.Fatal(err)
				}
				stamp := time.Unix(1700000000, 0)
				if strings.Contains(kind, "asset") {
					_, err = upsertAsset(db, resource, filepath.Base(resource), fileSignature{mtimeNS: stamp.UnixNano()})
				} else {
					_, err = upsertNote(db, resource, vaultpath.Basename(resource), fileSignature{mtimeNS: stamp.UnixNano()}, 1)
				}
				if err != nil {
					t.Fatal(err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
				// Make the legacy record fresh so stale detection cannot mask protection.
				if err := os.Chtimes(filepath.Join(vault, resource), stamp, stamp); err != nil {
					t.Fatal(err)
				}
				before, err := os.ReadFile(location.DBPath)
				if err != nil {
					t.Fatal(err)
				}
				resourceBefore, err := os.ReadFile(filepath.Join(vault, resource))
				if err != nil {
					t.Fatal(err)
				}
				switch operation {
				case "delete file":
					_, err = runMutationDelete(t, vault, DeleteOptions{Files: []string{"generated/A.md", resource}, RemoveFiles: true}, location)
				case "delete directory":
					_, err = runMutationDelete(t, vault, DeleteOptions{Files: []string{"generated/"}, RemoveFiles: true}, location)
				case "move file":
					_, err = runMutationMove(t, vault, MoveOptions{From: resource, To: "other/index.sqlite"}, location)
				case "move directory":
					_, err = runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "generated", ToDir: "other"}, location)
				default:
					opts := MoveTemplateOptions{From: resource, Template: "other/{basename}"}
					if strings.HasSuffix(operation, "directory") {
						opts.From = "generated/"
						opts.Directory = true
					}
					if strings.HasPrefix(operation, "plan") {
						_, err = PlanMoveTemplate(vault, opts, location)
					} else {
						_, err = runMutationMoveTemplate(t, vault, opts, location)
					}
				}
				if err == nil || !strings.Contains(err.Error(), "selected index resource") {
					t.Fatalf("mutation error = %v", err)
				}
				after, err := os.ReadFile(location.DBPath)
				if err != nil || !bytes.Equal(before, after) {
					t.Fatalf("DB changed: %v", err)
				}
				resourceAfter, err := os.ReadFile(filepath.Join(vault, resource))
				if err != nil || !bytes.Equal(resourceBefore, resourceAfter) {
					t.Fatalf("index resource changed: %v", err)
				}
				for name, want := range map[string]string{"A.md": "ordinary note\n", "asset.txt": "ordinary asset"} {
					got, err := os.ReadFile(filepath.Join(vault, "generated", name))
					if err != nil || string(got) != want {
						t.Fatalf("%s changed: %q, %v", name, got, err)
					}
				}
				if _, err := os.Stat(filepath.Join(vault, "other")); !os.IsNotExist(err) {
					t.Fatalf("destination created: %v", err)
				}
				db, err = openDBChecked(vault, location)
				if err != nil {
					t.Fatalf("DB cannot be reopened: %v", err)
				}
				defer db.Close()
				var count int
				if err := db.QueryRow("SELECT count(*) FROM nodes WHERE exists_flag = 1").Scan(&count); err != nil || count != 3 {
					t.Fatalf("registered count = %d, %v", count, err)
				}
			})
		}
	}
}
