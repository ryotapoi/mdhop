package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestPathIdentityQueryTag(t *testing.T) {
	filter, err := NewQueryFilter(Config{}, QueryFilterOptions{Hide: ExcludeConfig{Tags: []string{"J\u030c"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !filter.IsHidden(NodeInfo{Type: linkmodel.NodeTypeTag, Name: "#J\u030c"}) {
		t.Fatal("explicit hide did not match Unicode tag")
	}
}

func TestPathIdentityIncrementalExplicitLinks(t *testing.T) {
	vault := t.TempDir()
	index := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	full := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	writeStatusFile(t, vault, "Source.md", "[[d/J\u030c]]\n[[d/j\u030c]]\n")
	check := func(want []string) {
		t.Helper()
		if _, err := Build(vault, index); err != nil {
			t.Fatal(err)
		}
		if _, err := BuildFull(vault, full); err != nil {
			t.Fatal(err)
		}
		for _, location := range []Locations{index, full} {
			db, err := openSQLiteFixture(indexfs.FromLocation(disk.FromOS(location.DBPath)))
			if err != nil {
				t.Fatal(err)
			}
			rows, err := db.Query(`SELECT coalesce(t.path, t.type) FROM edges e
				JOIN nodes s ON s.id=e.source_id JOIN nodes t ON t.id=e.target_id
				WHERE s.path='Source.md' ORDER BY e.line_start`)
			if err != nil {
				db.Close()
				t.Fatal(err)
			}
			var got []string
			for rows.Next() {
				var path string
				if err := rows.Scan(&path); err != nil {
					t.Fatal(err)
				}
				got = append(got, path)
			}
			err = rows.Err()
			rows.Close()
			db.Close()
			if err != nil || strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("%s: targets %q, want %q; %v", location.DBPath, got, want, err)
			}
		}
	}
	check([]string{"phantom", "phantom"})
	writeStatusFile(t, vault, "d/J\u030c.md", "# Upper\n")
	check([]string{"d/J\u030c.md", "d/J\u030c.md"})
	if _, err := os.Stat(filepath.Join(vault, "d/j\u030c.md")); !errors.Is(err, os.ErrNotExist) {
		t.Log("Filesystem aliases these names")
		return
	}
	writeStatusFile(t, vault, "d/j\u030c.md", "# Lower\n")
	check([]string{"d/J\u030c.md", "d/ǰ.md"})
	if err := os.Remove(filepath.Join(vault, "d/J\u030c.md")); err != nil {
		t.Fatal(err)
	}
	check([]string{"d/ǰ.md", "d/ǰ.md"})
}

func TestPathIdentityScanExcludesIndexAssets(t *testing.T) {
	for _, operation := range []struct {
		name, source, want string
		run                func(string, Locations) error
	}{
		{"convert", "[[image.png]]\n", "[image.png](/images/image.png)\n", func(v string, l Locations) error {
			_, err := Convert(v, ConvertOptions{ToFormat: "markdown"}, l)
			return err
		}},
		{"repair", "[image](missing/image.png)\n", "[image](/images/image.png)\n", func(v string, l Locations) error {
			_, err := Repair(v, RepairOptions{}, l)
			return err
		}},
		{"simplify", "[[images/image.png]]\n", "[[image.png]]\n", func(v string, l Locations) error {
			_, err := Simplify(v, SimplifyOptions{}, l)
			return err
		}},
	} {
		t.Run(operation.name, func(t *testing.T) {
			vault := t.TempDir()
			location := Locations{DBPath: filepath.Join(vault, "image.png")}
			writeStatusFile(t, vault, "Source.md", operation.source)
			writeStatusFile(t, vault, "images/image.png", "image")
			if _, err := Build(vault, location); err != nil {
				t.Fatal(err)
			}
			before := mustReadFile(t, location.DBPath)
			if err := operation.run(vault, location); err != nil {
				t.Fatal(err)
			}
			if got := readVaultFile(t, vault, "Source.md"); got != operation.want {
				t.Fatalf("source = %q, want %q", got, operation.want)
			}
			if !bytes.Equal(mustReadFile(t, location.DBPath), before) {
				t.Fatal("index file changed")
			}
		})
	}
}

func TestPathIdentityMigrationAliases(t *testing.T) {
	root := t.TempDir()
	vault := filepath.Join(root, "Vault")
	writeStatusFile(t, root, "Vault/A.md", "# Note\n")
	alias := filepath.Join(root, "vault")
	if _, err := os.Stat(alias); os.IsNotExist(err) {
		t.Skip("filesystem distinguishes case")
	}
	legacy := filepath.Join(vault, dataDirName)
	writeStatusFile(t, vault, dataDirName+"/index.sqlite", "preserve")
	writeStatusFile(t, vault, "MDHOP.yaml", "build: {}\n")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(vault, strings.ToUpper(dataDirName)))
	if _, err := Migrate(alias); err == nil || !strings.Contains(err.Error(), "conflicts with migration targets") {
		t.Fatalf("migration placement error = %v", err)
	}
	if got := readVaultFile(t, legacy, "index.sqlite"); got != "preserve" {
		t.Fatalf("old index changed to %q", got)
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if dbPath(vault) != dbPath(alias) {
		t.Fatalf("cache split: %q vs %q", dbPath(vault), dbPath(alias))
	}
	writer, err := holdMutationWriter(vault)
	if err != nil {
		t.Fatal(err)
	}
	conflicting, conflict := holdMutationWriter(alias)
	if conflicting != nil {
		conflicting.Close()
	}
	writer.Close()
	if !errors.Is(conflict, ErrIndexLocked) {
		t.Fatalf("lock via another Vault spelling = %v", conflict)
	}

	if _, err := Migrate(alias); err != nil {
		t.Fatal(err)
	}
	for _, node := range queryNodes(t, dbPath(vault), "asset") {
		if strings.EqualFold(node.path, "mdhop.yaml") {
			t.Fatalf("legacy configuration is indexed: %+v", node)
		}
	}
}

func TestPathIdentityMovePreservesRequestedDiskName(t *testing.T) {
	vault := t.TempDir()
	index := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
	writeStatusFile(t, vault, "Source.md", "# Note\n")
	if _, err := Build(vault, index); err != nil {
		t.Fatal(err)
	}
	const requested = "Cafe\u0301.md"
	if _, err := runMutationMove(t, vault, MoveOptions{From: "Source.md", To: requested}, index); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(vault)
	if err != nil || len(entries) != 1 || entries[0].Name() != requested {
		t.Fatalf("directory entries = %v, want %q; %v", entries, requested, err)
	}
	nodes := queryNodes(t, index.DBPath, "note")
	if len(nodes) != 1 || nodes[0].path != "Café.md" {
		t.Fatalf("index paths = %+v, want Café.md", nodes)
	}
}

func TestPathIdentityBasenameFallbackMatchesBuild(t *testing.T) {
	paths := []string{"A.md", "a.md"}
	built, _, ok := newResolveMaps(testLogicalPaths(paths...), nil).lookupBasename(vaultpath.Normalize("sub/Source.md"), "A")
	if !ok || built != vaultpath.Normalize("a.md") {
		t.Fatalf("build resolved to %q, want a.md", built)
	}
	for _, order := range [][]string{paths, {"a.md", "A.md"}} {
		db := openTestDB(t, filepath.Join(t.TempDir(), "baseline.sqlite"))
		if err := indexdb.InitSchema(db, linkmodel.WikilinkStrict); err != nil {
			t.Fatal(err)
		}
		var wantID int64
		for _, path := range order {
			id, err := upsertNote(db, path, vaultpath.Basename(path), fileSignature{}, 1)
			if err != nil {
				t.Fatal(err)
			}
			if path == built.String() {
				wantID = id
			}
		}
		id, _, err := resolveBasenameFromDB(db, vaultpath.Normalize("sub/Source.md"), "A", linkOccur{})
		db.Close()
		if err != nil || id != wantID {
			t.Fatalf("DB selected id %d (%v), want %d for %q with order %q", id, err, wantID, built, order)
		}
	}
}

func TestPathIdentityMigrationPreservesHardlink(t *testing.T) {
	vault := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	writeStatusFile(t, vault, "A.md", "[backup](/backup.yaml)\n")
	writeStatusFile(t, vault, "MDHOP.yaml", "build: {}\n")
	legacy := filepath.Join(vault, "mdhop.yaml")
	if _, err := os.Stat(legacy); os.IsNotExist(err) {
		t.Skip("filesystem distinguishes case")
	} else if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(vault, "backup.yaml")
	if err := os.Link(filepath.Join(vault, "MDHOP.yaml"), backup); err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(vault); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy entry remains: %v", err)
	}
	if got := readVaultFile(t, vault, "backup.yaml"); got != "build: {}\n" {
		t.Fatalf("backup = %q", got)
	}
	status, err := Status(vault)
	if err != nil || len(status.Deleted) != 0 || len(status.Untracked) != 0 || len(status.Modified) != 0 {
		t.Fatalf("status = %+v; %v", status, err)
	}
	resolved, err := Resolve(vault, "A.md", "[backup](/backup.yaml)")
	if err != nil || resolved.Type != linkmodel.NodeTypeAsset || resolved.Path != "backup.yaml" {
		t.Fatalf("backup link = %+v; %v", resolved, err)
	}
}
