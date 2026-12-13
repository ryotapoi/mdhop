package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/testutil"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func getAssetNode(t *testing.T, dbp, path string) (id int64, name string) {
	t.Helper()
	db := openTestDB(t, dbp)
	defer db.Close()
	key := vaultpath.Normalize(path).AssetKey().String()
	if err := db.QueryRow("SELECT id, name FROM nodes WHERE node_key = ?", key).Scan(&id, &name); err != nil {
		t.Fatalf("asset node %q not found: %v", path, err)
	}
	return
}

func assetNodeExists(t *testing.T, dbp, path string) bool {
	t.Helper()
	db := openTestDB(t, dbp)
	defer db.Close()
	key := vaultpath.Normalize(path).AssetKey().String()
	var id int64
	err := db.QueryRow("SELECT id FROM nodes WHERE node_key = ?", key).Scan(&id)
	return err == nil
}

func TestContractAssetsAreTargetsAndNeverSources(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	writeVaultFile(t, vault, "orphan.txt", "[[A]] #tag\n")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	wantNodes := []nodeRow{
		{vaultpath.Normalize("doc.pdf").AssetKey().String(), linkmodel.NodeTypeAsset, "doc.pdf", "doc.pdf", 1},
		{vaultpath.Normalize("image.png").AssetKey().String(), linkmodel.NodeTypeAsset, "image.png", "image.png", 1},
		{vaultpath.Normalize("orphan.txt").AssetKey().String(), linkmodel.NodeTypeAsset, "orphan.txt", "orphan.txt", 1},
		{vaultpath.Normalize("sub/photo.jpg").AssetKey().String(), linkmodel.NodeTypeAsset, "photo.jpg", "sub/photo.jpg", 1},
	}
	if got := queryNodes(t, dbPath(vault), linkmodel.NodeTypeAsset); !reflect.DeepEqual(got, wantNodes) {
		t.Errorf("asset nodes = %+v, want %+v", got, wantNodes)
	}

	targets := map[string]string{}
	for _, e := range queryEdges(t, dbPath(vault), "A.md") {
		targets[e.rawLink] = e.targetKey
	}
	if want := map[string]string{"[[image.png]]": vaultpath.Normalize("image.png").AssetKey().String(), "[doc](doc.pdf)": vaultpath.Normalize("doc.pdf").AssetKey().String()}; !reflect.DeepEqual(targets, want) {
		t.Errorf("A.md targets = %v, want %v", targets, want)
	}
	for _, asset := range wantNodes {
		if edges := queryEdges(t, dbPath(vault), asset.path); len(edges) != 0 {
			t.Errorf("asset %s produced outgoing edges: %+v", asset.path, edges)
		}
	}
}

func TestBuildAssets_AmbiguousAssetLink(t *testing.T) {
	vault := copyVault(t, "vault_asset_ambiguous")
	_, err := buildStrict(vault)
	if err == nil {
		t.Fatal("expected build error for ambiguous asset link")
	}
	if !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("expected ambiguous error, got: %v", err)
	}
	if !strings.Contains(err.Error(), "(candidates: other/image.png, sub/image.png)") {
		t.Errorf("expected asset candidates in error, got: %v", err)
	}
}

func TestBuildAssets_HiddenFilesExcluded(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	os.WriteFile(filepath.Join(vault, ".hidden"), []byte("hidden"), 0o644)
	os.MkdirAll(filepath.Join(vault, ".git", "objects"), 0o755)
	os.WriteFile(filepath.Join(vault, ".git", "objects", "abc"), []byte("obj"), 0o644)

	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	dbp := dbPath(vault)
	if assetNodeExists(t, dbp, ".hidden") {
		t.Fatal(".hidden should not be registered")
	}
	if assetNodeExists(t, dbp, ".git/objects/abc") {
		t.Fatal(".git/objects/abc should not be registered")
	}
}

func TestStatsAssetsTotal(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := Stats(vault, StatsOptions{Fields: []string{"assets_total"}})
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if result.AssetsTotal != 4 {
		t.Fatalf("expected assets_total=4, got %d", result.AssetsTotal)
	}
}

func TestQueryAssetBacklinks(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := Query(vault, EntrySpec{File: "image.png"}, QueryOptions{
		Relations: []string{"backlinks"},
	})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if result.Entry.Type != linkmodel.NodeTypeAsset {
		t.Fatalf("expected entry type=asset, got %q", result.Entry.Type)
	}
	if len(result.Backlinks.Value()) != 1 {
		t.Fatalf("expected 1 backlink, got %d", len(result.Backlinks.Value()))
	}
	if result.Backlinks.Value()[0].Path != "A.md" {
		t.Fatalf("expected backlink from A.md, got %q", result.Backlinks.Value()[0].Path)
	}
}

func TestQueryNoteOutgoingIncludesAsset(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := Query(vault, EntrySpec{File: "A.md"}, QueryOptions{
		Relations: []string{"outgoing"},
	})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	// A.md → image.png, doc.pdf
	foundAsset := false
	for _, n := range result.Outgoing.Value() {
		if n.Type == linkmodel.NodeTypeAsset {
			foundAsset = true
			break
		}
	}
	if !foundAsset {
		t.Fatal("expected outgoing to include an asset node")
	}
}

func TestQueryAssetByName(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := Query(vault, EntrySpec{Name: "image.png"}, QueryOptions{
		Relations: []string{"backlinks"},
	})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if result.Entry.Type != linkmodel.NodeTypeAsset {
		t.Fatalf("expected entry type=asset, got %q", result.Entry.Type)
	}
}

func TestDeleteOrphanAsset(t *testing.T) {
	for _, removeFiles := range []bool{false, true} {
		t.Run(fmt.Sprintf("rm=%v", removeFiles), func(t *testing.T) {
			vault := copyVault(t, "vault_build_assets")
			if _, err := Build(vault); err != nil {
				t.Fatalf("build: %v", err)
			}
			// orphan.txt has no incoming edges, so it is removed rather than phantomized.
			if !removeFiles {
				if err := os.Remove(filepath.Join(vault, "orphan.txt")); err != nil {
					t.Fatal(err)
				}
			}
			result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"orphan.txt"}, RemoveFiles: removeFiles})
			if err != nil {
				t.Fatalf("delete: %v", err)
			}
			if len(result.Deleted) != 1 || result.Deleted[0] != "orphan.txt" {
				t.Fatalf("expected deleted=[orphan.txt], got %v", result.Deleted)
			}
			if assetNodeExists(t, dbPath(vault), "orphan.txt") {
				t.Fatal("orphan.txt should be completely deleted from DB")
			}
			if _, err := os.Stat(filepath.Join(vault, "orphan.txt")); !os.IsNotExist(err) {
				t.Fatalf("orphan.txt should be absent from disk, got %v", err)
			}
		})
	}
}

func TestDeleteAssetSymlinkToDirectory(t *testing.T) {
	for _, removeFiles := range []bool{true, false} {
		t.Run(fmt.Sprintf("rm=%v", removeFiles), func(t *testing.T) {
			const asset = "directory.png"
			vault := t.TempDir()
			target := filepath.Join(t.TempDir(), "target")
			targetFile := filepath.Join(target, "keep.txt")
			link := filepath.Join(vault, asset)
			if err := os.Mkdir(target, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(targetFile, []byte("keep"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			if _, err := Build(vault); err != nil {
				t.Fatal(err)
			}
			getAssetNode(t, dbPath(vault), asset)

			opts := DeleteOptions{Files: []string{asset}, RemoveFiles: removeFiles}
			rejected := DeleteOptions{Files: []string{asset + "/"}, RemoveFiles: true}
			wantError := "no files registered under directory: " + asset + "/"
			if !removeFiles {
				rejected = opts
				wantError = "file still exists on disk: " + asset
			}
			if _, err := runMutationDelete(t, vault, rejected); err == nil || !strings.HasPrefix(err.Error(), wantError) {
				t.Fatalf("delete error = %v, want prefix %q", err, wantError)
			}
			getAssetNode(t, dbPath(vault), asset)
			if got, err := os.Readlink(link); err != nil || got != target {
				t.Fatalf("link after rejected delete = %q, %v, want %q", got, err, target)
			}
			if !removeFiles {
				if err := os.Remove(link); err != nil {
					t.Fatal(err)
				}
			}

			result, err := runMutationDelete(t, vault, opts)
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Deleted) != 1 || result.Deleted[0] != asset {
				t.Errorf("deleted = %v, want [%s]", result.Deleted, asset)
			}
			if assetNodeExists(t, dbPath(vault), asset) {
				t.Error("asset remains in the index")
			}
			if _, err := os.Lstat(link); !os.IsNotExist(err) {
				t.Errorf("link should be absent, got %v", err)
			}
			if got, err := os.ReadFile(targetFile); err != nil || string(got) != "keep" {
				t.Errorf("target file = %q, %v, want unchanged", got, err)
			}
		})
	}
}

func TestDeleteAssetPhantomized(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Delete image.png (has incoming edge from A.md → phantomized).
	os.Remove(filepath.Join(vault, "image.png"))
	result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"image.png"}})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(result.Phantomed) != 1 || result.Phantomed[0] != "image.png" {
		t.Fatalf("expected phantomed=[image.png], got %v", result.Phantomed)
	}

	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	pk := vaultpath.PhantomName("image.png").String()
	var id int64
	err = db.QueryRow("SELECT id FROM nodes WHERE node_key = ?", pk).Scan(&id)
	if err != nil {
		t.Fatalf("phantom image.png not found: %v", err)
	}
}

func TestDeleteDirWithAssets(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	result, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{"sub/"}, RemoveFiles: true})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}

	totalProcessed := len(result.Deleted) + len(result.Phantomed)
	if totalProcessed != 2 {
		t.Fatalf("expected 2 processed files, got deleted=%d phantomed=%d", len(result.Deleted), len(result.Phantomed))
	}
	for _, path := range []string{"sub/B.md", "sub/photo.jpg"} {
		if _, err := os.Stat(filepath.Join(vault, path)); !os.IsNotExist(err) {
			t.Errorf("%s should be deleted from disk, got %v", path, err)
		}
	}
	if assetNodeExists(t, dbPath(vault), "sub/photo.jpg") {
		t.Fatal("sub/photo.jpg should be deleted from the index")
	}
}

func TestMoveAsset_BasenameUnchanged_NoRewrite(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Move image.png → images/image.png (same basename, unique → no rewrite needed).
	os.MkdirAll(filepath.Join(vault, "images"), 0o755)
	os.Rename(filepath.Join(vault, "image.png"), filepath.Join(vault, "images", "image.png"))

	result, err := runMutationMove(t, vault, MoveOptions{From: "image.png", To: "images/image.png"})
	if err != nil {
		t.Fatalf("move: %v", err)
	}

	// Basename link [[image.png]] still resolves correctly → no rewrite.
	if len(result.Rewritten) != 0 {
		t.Fatalf("expected no rewrites (basename unchanged, unique), got %v", result.Rewritten)
	}

	if !assetNodeExists(t, dbPath(vault), "images/image.png") {
		t.Fatal("asset node should exist at new path")
	}
	if assetNodeExists(t, dbPath(vault), "image.png") {
		t.Fatal("asset node should not exist at old path")
	}
}

func TestMoveDirWithAssets(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	os.MkdirAll(filepath.Join(vault, "archive"), 0o755)
	os.Rename(filepath.Join(vault, "sub"), filepath.Join(vault, "archive", "sub"))

	result, err := runMutationMoveDir(t, vault, MoveDirOptions{FromDir: "sub", ToDir: "archive/sub"})
	if err != nil {
		t.Fatalf("movedir: %v", err)
	}

	if len(result.Moved) < 2 {
		t.Fatalf("expected at least 2 moved files, got %d", len(result.Moved))
	}
	foundNote := false
	foundAsset := false
	for _, m := range result.Moved {
		if m.From == "sub/B.md" && m.To == "archive/sub/B.md" {
			foundNote = true
		}
		if m.From == "sub/photo.jpg" && m.To == "archive/sub/photo.jpg" {
			foundAsset = true
		}
	}
	if !foundNote {
		t.Fatal("expected sub/B.md in moved files")
	}
	if !foundAsset {
		t.Fatal("expected sub/photo.jpg in moved files")
	}

	if !assetNodeExists(t, dbPath(vault), "archive/sub/photo.jpg") {
		t.Fatal("photo.jpg should be at new path")
	}
	if assetNodeExists(t, dbPath(vault), "sub/photo.jpg") {
		t.Fatal("photo.jpg should not be at old path")
	}
}

func TestAddAssetLinkResolvesToAsset(t *testing.T) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "Base.md", "base note\n")
	writeVaultFile(t, vault, "image.png", "image data")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}
	getAssetNode(t, dbPath(vault), "image.png")

	writeVaultFile(t, vault, "Unrelated.md", "unrelated note\n")
	if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{"Unrelated.md"}}); err != nil {
		t.Fatalf("add unrelated note: %v", err)
	}
	writeVaultFile(t, vault, "Linker.md", "![[image.png]]\n")
	if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{"Linker.md"}}); err != nil {
		t.Fatalf("add linking note: %v", err)
	}

	result, err := Query(vault, EntrySpec{File: "Linker.md"}, QueryOptions{
		Relations: []string{"outgoing"},
	})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(result.Outgoing.Value()) != 1 || result.Outgoing.Value()[0].Type != linkmodel.NodeTypeAsset || result.Outgoing.Value()[0].Path != "image.png" {
		t.Fatalf("expected only the image.png asset as the outgoing link, got %+v", result.Outgoing.Value())
	}
}

func TestAddNewAssetOnDiskResolvedAsPhantom(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	os.WriteFile(filepath.Join(vault, "new_asset.png"), []byte("NEW"), 0o644)
	os.WriteFile(filepath.Join(vault, "NewLinker.md"), []byte("![[new_asset.png]]\n"), 0o644)
	result, err := runMutationAdd(t, vault, AddOptions{Files: []string{"NewLinker.md"}})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if len(result.Added) != 1 {
		t.Fatalf("expected 1 added, got %d", len(result.Added))
	}

	db := openTestDB(t, dbPath(vault))
	defer db.Close()

	pk := vaultpath.PhantomName("new_asset.png").String()
	var phantomID int64
	err = db.QueryRow("SELECT id FROM nodes WHERE node_key = ?", pk).Scan(&phantomID)
	if err != nil {
		t.Fatalf("expected phantom for new_asset.png, got error: %v", err)
	}
}

func TestContractUpdateKeepsAssetsAfterRemovingLastLinks(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	if _, err := Build(vault); err != nil {
		t.Fatalf("build: %v", err)
	}

	writeVaultFile(t, vault, "A.md", "no links anymore\n")
	_, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{"A.md"}})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if edges := queryEdges(t, dbPath(vault), "A.md"); len(edges) != 0 {
		t.Fatalf("update did not remove A.md's edges: %+v", edges)
	}

	for _, path := range []string{"image.png", "doc.pdf", "sub/photo.jpg"} {
		if !assetNodeExists(t, dbPath(vault), path) {
			t.Errorf("%s should remain indexed as an asset", path)
		}
	}
}

func TestContractMoveAndDeleteRejectUnregisteredAsset(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	const path = "unregistered.pdf"
	writeVaultFile(t, vault, path, "asset created after build\n")

	for _, tc := range []struct {
		name      string
		operation func(*testing.T) error
	}{
		{"move", func(t *testing.T) error {
			_, err := runMutationMove(t, vault, MoveOptions{From: path, To: "renamed.pdf"})
			return err
		}},
		{"delete", func(t *testing.T) error {
			_, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{path}})
			return err
		}},
		{"delete-rm", func(t *testing.T) error {
			_, err := runMutationDelete(t, vault, DeleteOptions{Files: []string{path}, RemoveFiles: true})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.AssertVaultUntouched(t, vault, dbPath(vault), func() {
				if err := tc.operation(t); !errors.Is(err, ErrFileNotRegistered) {
					t.Errorf("operation returned %v, want ErrFileNotRegistered", err)
				}
			})
		})
	}
}

func TestQueryAssetTwoHop(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	if err := os.WriteFile(filepath.Join(vault, "C.md"), []byte("![[image.png]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	result, err := Query(vault, EntrySpec{File: "A.md"}, QueryOptions{Relations: []string{FieldQueryTwoHop}})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, target := range result.TwoHop.Value() {
		if target.Path != "C.md" {
			continue
		}
		for _, relation := range target.Relation {
			if relation.Type == linkmodel.NodeTypeAsset && relation.Path == "image.png" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("expected C.md related via image.png: %+v", result.TwoHop.Value())
	}
}

func TestQueryAssetViaFilter(t *testing.T) {
	vault := copyVault(t, "vault_build_assets")
	if err := os.WriteFile(filepath.Join(vault, "C.md"), []byte("![[image.png]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	filter, err := NewQueryFilter(Config{}, QueryFilterOptions{ViaExclude: ExcludeConfig{Paths: []string{"image.png"}}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := Query(vault, EntrySpec{File: "A.md"}, QueryOptions{Relations: []string{FieldQueryTwoHop}, Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range result.TwoHop.Value() {
		for _, relation := range target.Relation {
			if relation.Path == "image.png" {
				t.Fatal("excluded asset connector retained")
			}
		}
	}
}
