package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

const buildPlacementTOML = "[build]\nexclude_paths = [\"ignored.md\"]\n"

func TestBuildRejectsConfigAtPublicationPath(t *testing.T) {
	for _, mode := range []string{"incremental", "full"} {
		for _, scenario := range []string{"default config", "explicit config", "default origin", "missing default", "symlink chain", "symlink parent", "symlink before dotdot", "dangling config parent", "relative vault"} {
			t.Run(mode+"/"+scenario, func(t *testing.T) {
				root := t.TempDir()
				vault := filepath.Join(root, "vault")
				buildTestWrite(t, vault, "Note.md", "# Note\n")
				t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
				config := filepath.Join(vault, "mdhop.toml")
				location := Locations{DBPath: config}
				switch scenario {
				case "explicit config":
					config = filepath.Join(root, "settings.toml")
					location = Locations{DBPath: config, ConfigPath: config}
				case "default origin":
					location = Locations{}
					if _, err := Build(vault, location); err != nil {
						t.Fatal(err)
					}
					db := dbPath(vault)
					if err := os.Remove(db + indexLockSuffix); err != nil {
						t.Fatal(err)
					}
					config = filepath.Join(filepath.Dir(db), cacheOriginName)
					location.ConfigPath = config
				case "missing default":
					alias := filepath.Join(root, "vault-alias")
					if err := os.Symlink(vault, alias); err != nil {
						t.Fatal(err)
					}
					location.DBPath = filepath.Join(alias, "mdhop.toml")
				case "symlink chain":
					location.DBPath = filepath.Join(root, "index.sqlite")
					if err := os.Symlink("settings.toml", location.DBPath); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink("../index.sqlite", config); err != nil {
						t.Fatal(err)
					}
					config = filepath.Join(root, "settings.toml")
				case "symlink parent":
					location.DBPath = filepath.Join(root, "index.sqlite")
					if err := os.Symlink("vault", location.DBPath); err != nil {
						t.Fatal(err)
					}
					location.ConfigPath = location.DBPath + string(os.PathSeparator) + "mdhop.toml"
				case "symlink before dotdot":
					indexes := filepath.Join(root, "indexes")
					if err := os.MkdirAll(filepath.Join(indexes, "nested"), 0o700); err != nil {
						t.Fatal(err)
					}
					shortcut := filepath.Join(vault, "shortcut")
					if err := os.Symlink(filepath.Join(indexes, "nested"), shortcut); err != nil {
						t.Fatal(err)
					}
					config = filepath.Join(indexes, "index.sqlite")
					location.DBPath = config
					location.ConfigPath = shortcut + string(os.PathSeparator) + "../index.sqlite"
				case "dangling config parent":
					location.DBPath = filepath.Join(root, "future", "index.sqlite")
					if err := os.Symlink("future", filepath.Join(root, "alias")); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink("../alias/index.sqlite", config); err != nil {
						t.Fatal(err)
					}
				case "relative vault":
					working := filepath.Join(root, "elsewhere", "working")
					if err := os.MkdirAll(working, 0o700); err != nil {
						t.Fatal(err)
					}
					alias := filepath.Join(root, "working")
					if err := os.Symlink(working, alias); err != nil {
						t.Fatal(err)
					}
					t.Chdir(working)
					t.Setenv("PWD", alias)
					if cwd, err := os.Getwd(); err != nil || cwd != alias {
						t.Skip("working directory does not preserve PWD alias")
					}
					vault = "../vault"
				}
				if scenario != "missing default" && scenario != "dangling config parent" {
					buildTestWrite(t, filepath.Dir(config), filepath.Base(config), buildPlacementTOML)
				}
				assertBuildConfigPlacementRejected(t, root, vault, mode == "full", location)
			})
		}
	}
}

func TestBuildRejectsAlternateConfigSpellings(t *testing.T) {
	for _, spelling := range indexSpellings() {
		t.Run(spelling.description, func(t *testing.T) {
			vault := t.TempDir()
			buildTestWrite(t, vault, spelling.selected, buildPlacementTOML)
			db := filepath.Join(vault, spelling.selected)
			config := filepath.Join(vault, spelling.alternate)
			requireSameIndexEntry(t, db, config)
			if err := os.Link(db, filepath.Join(vault, "other.toml")); err != nil {
				t.Fatal(err)
			}
			for _, location := range []Locations{{DBPath: db, ConfigPath: config}, {DBPath: config, ConfigPath: db}} {
				before := buildPlacementTree(t, vault)
				_, err := BuildFull(vault, location)
				if err == nil || !strings.Contains(err.Error(), "configuration file conflicts with build output") {
					t.Errorf("build error = %v, want configuration placement conflict", err)
				}
				if after := buildPlacementTree(t, vault); !reflect.DeepEqual(before, after) {
					t.Fatalf("build changed files or directory entries\nbefore: %v\nafter: %v", before, after)
				}
			}
		})
	}
}

func TestBuildRejectsIndexReplacingVaultAlias(t *testing.T) {
	root := t.TempDir()
	vault := filepath.Join(root, "vault")
	buildTestWrite(t, vault, "Note.md", "# Note\n")
	index := filepath.Join(root, "index.sqlite")
	if err := os.Symlink(vault, index); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(index, alias); err != nil {
		t.Fatal(err)
	}
	before := buildPlacementTree(t, root)
	mode := linkmodel.WikilinkStrict
	opts := BuildOptions{Full: true, WikilinkMode: &mode}
	if _, err := BuildWithOptions(alias, opts, nil, Locations{DBPath: index}); err == nil {
		t.Error("build accepted replacing a symlink to the vault with its index")
	}
	if after := buildPlacementTree(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("build changed files or directory entries\nbefore: %v\nafter: %v", before, after)
	}
}

func TestBuildDistinguishesMissingDefaultConfigByFilesystem(t *testing.T) {
	vault := t.TempDir()
	db := filepath.Join(vault, "MdHop.toml")
	config := filepath.Join(vault, "mdhop.toml")
	buildTestWrite(t, vault, filepath.Base(db), "")
	_, lookupErr := os.Lstat(config)
	if lookupErr != nil && !os.IsNotExist(lookupErr) {
		t.Fatal(lookupErr)
	}
	if err := os.Remove(db); err != nil {
		t.Fatal(err)
	}
	location := Locations{DBPath: db}
	if os.IsNotExist(lookupErr) {
		if _, err := BuildFull(vault, location); err != nil {
			t.Fatal(err)
		}
		assertPathAbsent(t, config)
		return
	}
	assertBuildConfigPlacementRejected(t, vault, vault, true, location)
}

func TestBuildRejectsConfigAtSQLiteSidecar(t *testing.T) {
	for _, scenario := range []string{"-journal", "-wal", "-shm", "symlinked DB", "hardlinked sidecar"} {
		t.Run(scenario, func(t *testing.T) {
			root := t.TempDir()
			vault := filepath.Join(root, "vault")
			buildTestWrite(t, vault, "Note.md", "# Note\n")
			location := Locations{DBPath: filepath.Join(root, "index.sqlite")}
			if _, err := Build(vault, location); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(location.DBPath + indexLockSuffix); err != nil {
				t.Fatal(err)
			}
			if scenario == "-shm" {
				db := openTestDB(t, location.DBPath)
				var mode string
				if err := db.QueryRow("PRAGMA journal_mode = WAL").Scan(&mode); err != nil || mode != "wal" {
					t.Fatalf("journal mode = %q, %v", mode, err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			suffix := scenario
			if scenario == "symlinked DB" || scenario == "hardlinked sidecar" {
				suffix = rollbackJournalSuffix
			}
			sidecar := location.DBPath + suffix
			buildTestWrite(t, root, filepath.Base(sidecar), buildPlacementTOML)
			location.ConfigPath = sidecar
			switch scenario {
			case "symlinked DB":
				alias := filepath.Join(root, "alias.sqlite")
				if err := os.Symlink(filepath.Base(location.DBPath), alias); err != nil {
					t.Fatal(err)
				}
				location.DBPath = alias
			case "hardlinked sidecar":
				location.ConfigPath = filepath.Join(vault, "settings.toml")
				if err := os.Link(sidecar, location.ConfigPath); err != nil {
					t.Fatal(err)
				}
			}
			assertBuildConfigPlacementRejected(t, root, vault, false, location)
		})
	}
}

func TestBuildAcceptsConfigAtIndependentEntry(t *testing.T) {
	for _, name := range []string{"origin.json", "hardlink", "hardlink with alternate spelling"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			vault := filepath.Join(root, "vault")
			buildTestWrite(t, vault, "Note.md", "# Note\n")
			config := filepath.Join(root, "origin.json")
			buildTestWrite(t, root, filepath.Base(config), buildPlacementTOML)
			db := filepath.Join(root, "index.sqlite")
			if name != "origin.json" {
				if err := os.Link(config, db); err != nil {
					t.Fatal(err)
				}
			}
			if name == "hardlink with alternate spelling" {
				alternate := filepath.Join(root, "ORIGIN.JSON")
				requireSameIndexEntry(t, config, alternate)
				config = alternate
			}
			if _, err := BuildFull(vault, Locations{DBPath: db, ConfigPath: config}); err != nil {
				t.Fatal(err)
			}
			if got := mustReadFile(t, config); !bytes.Equal(got, []byte(buildPlacementTOML)) {
				t.Fatalf("configuration changed to %q", got)
			}
			if got := mustReadFile(t, db); !bytes.HasPrefix(got, []byte("SQLite format 3\x00")) {
				t.Fatal("index was not published")
			}
		})
	}
}

func TestBuildFullKeepsConfigBesideSymlinkTarget(t *testing.T) {
	root := t.TempDir()
	vault := filepath.Join(root, "vault")
	buildTestWrite(t, vault, "Note.md", "# Note\n")
	archived := filepath.Join(root, "archived.sqlite")
	if _, err := Build(vault, Locations{DBPath: archived}); err != nil {
		t.Fatal(err)
	}
	oldIndex := mustReadFile(t, archived)
	current := filepath.Join(root, "current.sqlite")
	if err := os.Symlink(filepath.Base(archived), current); err != nil {
		t.Fatal(err)
	}
	config := archived + "-wal"
	buildTestWrite(t, root, filepath.Base(config), buildPlacementTOML)
	buildTestWrite(t, vault, "New.md", "# New\n")
	location := Locations{DBPath: current, ConfigPath: config}
	assertBuildConfigPlacementRejected(t, root, vault, false, location)

	if _, err := BuildFull(vault, location); err != nil {
		t.Fatal(err)
	}
	if got := mustReadFile(t, archived); !bytes.Equal(got, oldIndex) {
		t.Fatal("archived index changed")
	}
	if got := mustReadFile(t, config); !bytes.Equal(got, []byte(buildPlacementTOML)) {
		t.Fatalf("configuration changed to %q", got)
	}
	if got := mustReadFile(t, current); !bytes.HasPrefix(got, []byte("SQLite format 3\x00")) || bytes.Equal(got, oldIndex) {
		t.Fatal("new index was not published at the symlink path")
	}
}

func TestBuildRejectsConfigSharingDBDuringJournalRecovery(t *testing.T) {
	for _, mode := range []string{"hardlink", "symlink"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			vault := filepath.Join(root, "vault")
			for i := range 120 {
				buildTestWrite(t, vault, fmt.Sprintf("Note-%03d.md", i), "#topic\n")
			}
			db := filepath.Join(root, "index.sqlite")
			if _, err := Build(vault, Locations{DBPath: db}); err != nil {
				t.Fatal(err)
			}
			leaveHotBuildJournal(t, db)
			if err := os.Remove(db + indexLockSuffix); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(root, "settings.toml")
			if mode == "hardlink" {
				if err := os.Link(db, config); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Rename(db, config); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(db+rollbackJournalSuffix, config+rollbackJournalSuffix); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Base(config), db); err != nil {
					t.Fatal(err)
				}
			}
			buildTestWrite(t, root, filepath.Base(config), buildPlacementTOML)
			location := Locations{DBPath: db, ConfigPath: config}
			assertBuildConfigPlacementRejected(t, root, vault, mode == "hardlink", location)
			if mode == "symlink" {
				if _, err := BuildFull(vault, location); err != nil {
					t.Fatal(err)
				}
				if got := mustReadFile(t, config); !bytes.Equal(got, []byte(buildPlacementTOML)) {
					t.Fatalf("configuration changed to %q", got)
				}
			}
		})
	}
}

func assertBuildConfigPlacementRejected(t *testing.T, root, vault string, full bool, location Locations) {
	t.Helper()
	before := buildPlacementTree(t, root)
	_, err := BuildWithRecovery(vault, full, nil, location)
	if err == nil {
		t.Errorf("build error = %v, want configuration conflict", err)
	}
	if after := buildPlacementTree(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("build changed files or directory entries\nbefore: %v\nafter: %v", before, after)
	}
}

func buildPlacementTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		switch {
		case entry.IsDir():
			tree[relative] = "directory"
		case entry.Type()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			tree[relative] = "symlink:" + target
		default:
			hash := sha256.Sum256(mustReadFile(t, path))
			tree[relative] = hex.EncodeToString(hash[:])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}
