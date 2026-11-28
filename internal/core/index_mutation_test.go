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
)

func TestIndexWriterLock(t *testing.T) {
	vault := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "new-cache"))
	writeStatusFile(t, vault, "A.md", "A\n")
	dbPath, err := resolveDBPath(vault)
	if err != nil {
		t.Fatal(err)
	}
	assertPathAbsent(t, filepath.Dir(dbPath))
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	lockPath := dbPath + indexLockSuffix
	original, err := os.Stat(lockPath)
	if err != nil {
		t.Fatal(err)
	}

	mutation, err := BeginIndexMutation(vault)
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
				_, err = Update(vault, UpdateOptions{Files: []string{"A.md"}})
			case "delete":
				_, err = Delete(vault, DeleteOptions{Files: []string{"A.md"}, RemoveFiles: true})
			case "add":
				_, err = Add(vault, AddOptions{Files: []string{"A.md"}})
			case "disambiguate":
				_, err = Disambiguate(vault, DisambiguateOptions{Name: "A"})
			case "set":
				_, err = Set(vault, SetOptions{File: "../A.md", Key: "status", Value: "ready"})
			case "move":
				_, err = Move(vault, MoveOptions{From: "A.md", To: "B.md"})
			case "move-dir":
				_, err = MoveDir(vault, MoveDirOptions{FromDir: "old", ToDir: "new"})
			case "move-template":
				_, err = MoveTemplate(vault, MoveTemplateOptions{From: "A.md", Template: "new/{basename}"})
			}
			if !errors.Is(err, ErrIndexLocked) || !strings.Contains(err.Error(), lockPath) {
				t.Errorf("%s error = %v, want ErrIndexLocked with %s", writer, err, lockPath)
			}
		}
	}()
	if _, err := Set(vault, SetOptions{File: "A.md", Key: "status", Value: "ready"}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(lockPath); err != nil || !os.SameFile(original, info) {
		t.Fatalf("lock file replaced or removed: %v", err)
	}
}

func TestIndexLockCaseAliasProtection(t *testing.T) {
	vault := t.TempDir()
	location := Locations{DBPath: filepath.Join(vault, "notes.sqlite")}
	const alternate = "notes.sqlite.LOCK"
	alternatePath := filepath.Join(vault, alternate)
	const content = "existing lock file"
	writeStatusFile(t, vault, alternate, content)
	lockPath := location.DBPath + indexLockSuffix
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	lock, err := os.Stat(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	alias, err := os.Stat(alternatePath)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(alias, lock) {
		if _, err := Delete(vault, DeleteOptions{Files: []string{alternate}, RemoveFiles: true}, location); err != nil {
			t.Fatalf("ordinary asset with a different filesystem identity: %v", err)
		}
		assertPathAbsent(t, alternatePath)
		if _, err := os.Stat(lockPath); err != nil {
			t.Fatal(err)
		}
		return
	}

	stats, err := Stats(vault, StatsOptions{}, location)
	if err != nil || stats.AssetsTotal != 0 {
		t.Fatalf("lock alias was indexed: stats=%+v, error=%v", stats, err)
	}
	if _, err := Add(vault, AddOptions{Files: []string{alternate}}, location); err == nil ||
		!strings.Contains(err.Error(), "selected index resource") {
		t.Fatalf("add lock alias: %v", err)
	}
	db, err := openDBChecked(vault, location)
	if err != nil {
		t.Fatal(err)
	}
	_, insertErr := upsertAsset(db, alternate, alternate, alias.ModTime().Unix())
	closeErr := db.Close()
	if err := errors.Join(insertErr, closeErr); err != nil {
		t.Fatal(err)
	}
	if _, err := Move(vault, MoveOptions{From: alternate, To: "moved.txt"}, location); err == nil ||
		!strings.Contains(err.Error(), "selected index resource") {
		t.Fatalf("move lock alias: %v", err)
	}
	if _, err := Delete(vault, DeleteOptions{Files: []string{alternate}, RemoveFiles: true}, location); err == nil ||
		!strings.Contains(err.Error(), "selected index resource") {
		t.Fatalf("delete lock alias: %v", err)
	}
	assertPathAbsent(t, filepath.Join(vault, "moved.txt"))
	if info, err := os.Stat(lockPath); err != nil || !os.SameFile(lock, info) {
		t.Fatalf("lock file replaced or removed: %v", err)
	}
	if got := mustReadFile(t, alternatePath); string(got) != content {
		t.Fatalf("lock contents changed: %q", got)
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
	for _, spelling := range []string{"exact", "parent-alias", "parent-traversal", "config-symlink", "case-alias"} {
		t.Run(spelling, func(t *testing.T) {
			vault := t.TempDir()
			writeStatusFile(t, vault, "A.md", "A\n")
			location := Locations{DBPath: filepath.Join(vault, "notes.sqlite")}
			if spelling == "parent-traversal" {
				outer := filepath.Join(vault, "outer")
				target := filepath.Join(outer, "subdir")
				if err := os.MkdirAll(target, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, filepath.Join(vault, "alias")); err != nil {
					t.Fatal(err)
				}
				location.DBPath = filepath.Join(outer, "notes.sqlite")
			}
			lockPath := location.DBPath + indexLockSuffix
			switch spelling {
			case "exact":
				location.ConfigPath = lockPath
			case "parent-alias":
				alias := filepath.Join(t.TempDir(), "alias")
				if err := os.Symlink(vault, alias); err != nil {
					t.Fatal(err)
				}
				location.ConfigPath = filepath.Join(alias, filepath.Base(lockPath))
			case "parent-traversal":
				separator := string(os.PathSeparator)
				location.ConfigPath = strings.Join([]string{vault, "alias", "..", filepath.Base(lockPath)}, separator)
			case "config-symlink":
				location.ConfigPath = filepath.Join(vault, "config.toml")
				if err := os.Symlink(filepath.Base(lockPath), location.ConfigPath); err != nil {
					t.Fatal(err)
				}
			case "case-alias":
				if _, err := os.Stat(filepath.Join(vault, "a.MD")); os.IsNotExist(err) {
					t.Skip("filesystem distinguishes the two spellings")
				} else if err != nil {
					t.Fatal(err)
				}
				location.ConfigPath = location.DBPath + ".LOCK"
			}
			for range 2 {
				if _, err := Build(vault, location); err == nil {
					t.Error("build used a lock file as the explicit configuration")
				}
				if mutation, err := BeginIndexMutation(vault, location); err == nil {
					mutation.Close()
					t.Error("mutation accepted a lock file as the explicit configuration")
				}
				assertPathAbsent(t, lockPath)
				assertPathAbsent(t, location.DBPath)
			}
		})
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
	mutation, err := BeginIndexMutation(vault, location)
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
			_, err = Add(vault, AddOptions{Files: []string{"new/A.md", resource}, AutoDisambiguate: true}, location)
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
			if _, err := Add(vault, AddOptions{Files: []string{"other.sqlite"}}, location); err == nil || !strings.Contains(err.Error(), "Markdown note (.md)") {
				t.Fatalf("non-Markdown add error = %v", err)
			}
		})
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
					_, err = upsertAsset(db, resource, filepath.Base(resource), stamp.Unix())
				} else {
					_, err = upsertNote(db, resource, basename(resource), stamp.Unix(), 1)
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
					_, err = Delete(vault, DeleteOptions{Files: []string{"generated/A.md", resource}, RemoveFiles: true}, location)
				case "delete directory":
					_, err = Delete(vault, DeleteOptions{Files: []string{"generated/"}, RemoveFiles: true}, location)
				case "move file":
					_, err = Move(vault, MoveOptions{From: resource, To: "other/index.sqlite"}, location)
				case "move directory":
					_, err = MoveDir(vault, MoveDirOptions{FromDir: "generated", ToDir: "other"}, location)
				default:
					opts := MoveTemplateOptions{From: resource, Template: "other/{basename}"}
					if strings.HasSuffix(operation, "directory") {
						opts.From = "generated/"
						opts.Directory = true
					}
					if strings.HasPrefix(operation, "plan") {
						_, err = PlanMoveTemplate(vault, opts, location)
					} else {
						_, err = MoveTemplate(vault, opts, location)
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
