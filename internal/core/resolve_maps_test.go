package core

import (
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func assertLookup(t *testing.T, name string, path string, typ linkmodel.NodeType, ok bool, wantPath string, wantType linkmodel.NodeType) {
	t.Helper()
	if wantPath == "" {
		if ok {
			t.Errorf("%s = (%q, %q), want not found", name, path, typ)
		}
		return
	}
	if !ok || path != wantPath || typ != wantType {
		t.Errorf("%s = (%q, %q, %v), want (%q, %q)", name, path, typ, ok, wantPath, wantType)
	}
}

func TestResolveMapsNotePaths(t *testing.T) {
	rm := newResolveMaps(nil, nil)
	rm.addNote(vaultpath.Normalize("Sub/Note.MD"))

	for _, input := range []string{"Sub/Note.MD", "sub/note.md", "SUB/NOTE", "sub//note"} {
		path, typ, ok := rm.lookupPath(vaultpath.Normalize(input))
		assertLookup(t, "lookupPath(vaultpath.Normalize("+input+"))", path.String(), typ, ok, "Sub/Note.MD", linkmodel.NodeTypeNote)
	}
	// Node IDs are registered only after the DB insert.
	if _, ok := rm.pathToID[vaultpath.Normalize("Sub/Note.MD")]; ok {
		t.Error("addNote registered a node ID")
	}
	rm.registerNote(vaultpath.Normalize("Sub//Note.MD"), 42)
	if got, ok := rm.pathToID[vaultpath.Normalize("Sub/Note.MD")]; !ok || got != 42 {
		t.Errorf("pathToID[Sub/Note.MD] = %d, ok=%v; want 42", got, ok)
	}
}

func TestResolveMapsNoteBasenames(t *testing.T) {
	sourcePath := vaultpath.Normalize("sub/Source.md")
	rm := newResolveMaps(nil, nil)
	for _, path := range []string{"Root.md", "sub/Unique.md", "sub/Dup.md", "other/Dup.md", "sub/Prior.md", "Prior.md", "sub/Extra.md"} {
		rm.addNote(vaultpath.Normalize(path))
	}
	rm.registerNote(vaultpath.Normalize("sub/Unique.md"), 1)
	rm.registerNote(vaultpath.Normalize("sub/Dup.md"), 2)
	rm.registerNote(vaultpath.Normalize("other/Dup.md"), 3)

	// Root files resolve immediately; unique subdirectory basenames need a rebuild.
	path, typ, ok := rm.lookupBasename(sourcePath, "root")
	assertLookup(t, "root before rebuild", path.String(), typ, ok, "Root.md", linkmodel.NodeTypeNote)
	path, typ, ok = rm.lookupBasename(sourcePath, "unique")
	assertLookup(t, "unique before rebuild", path.String(), typ, ok, "", "")

	// Extra paths cover notes whose node IDs are not registered yet.
	rm.rebuildBasenameToPath(testLogicalPaths("sub/Extra.md"))
	for _, tt := range []struct{ target, want string }{
		{"UNIQUE", "sub/Unique.md"},
		{"extra", "sub/Extra.md"},
		{"Root", "Root.md"},
		{"dup", ""},
		{"prior", "Prior.md"},
	} {
		path, typ, ok := rm.lookupBasename(sourcePath, tt.target)
		assertLookup(t, "lookupBasename("+tt.target+")", path.String(), typ, ok, tt.want, linkmodel.NodeTypeNote)
	}
	if !isAmbiguousBasenameLink("dup", rm) {
		t.Error("duplicate basename is not ambiguous")
	}
}

func TestResolveMapsRemoveNote(t *testing.T) {
	sourcePath := vaultpath.Normalize("sub/Source.md")
	rm := newResolveMaps(testLogicalPaths("sub/A.md", "other/A.md", "B.md"), nil)
	rm.registerNote(vaultpath.Normalize("sub/A.md"), 1)
	rm.registerNote(vaultpath.Normalize("other/A.md"), 2)
	rm.registerNote(vaultpath.Normalize("B.md"), 3)

	rm.removeNote(vaultpath.Normalize("sub/A.md"))
	rm.removeNote(vaultpath.Normalize("B.md"))
	rm.rebuildBasenameToPath(nil)

	for _, input := range []string{"sub/A.md", "sub/A", "B.md"} {
		path, typ, ok := rm.lookupPath(vaultpath.Normalize(input))
		assertLookup(t, "removed lookupPath(vaultpath.Normalize("+input+"))", path.String(), typ, ok, "", "")
	}
	path, typ, ok := rm.lookupPath(vaultpath.Normalize("other/a"))
	assertLookup(t, "remaining lookupPath", path.String(), typ, ok, "other/A.md", linkmodel.NodeTypeNote)
	// The remaining duplicate becomes the unique basename target.
	path, typ, ok = rm.lookupBasename(sourcePath, "a")
	assertLookup(t, "remaining lookupBasename", path.String(), typ, ok, "other/A.md", linkmodel.NodeTypeNote)
	path, typ, ok = rm.lookupBasename(sourcePath, "b")
	assertLookup(t, "removed root lookupBasename", path.String(), typ, ok, "", "")
	if isAmbiguousBasenameLink("a", rm) {
		t.Error("basename still ambiguous after removing a duplicate")
	}
	if _, ok := rm.pathToID[vaultpath.Normalize("sub/A.md")]; ok {
		t.Error("removed note keeps its node ID")
	}
}

func TestResolveMapsAssets(t *testing.T) {
	sourcePath := vaultpath.Normalize("sub/Source.md")
	rm := newResolveMaps(nil, nil)
	for _, path := range []string{"Sub/IMAGE.PNG", "logo.png", "a/dup.png", "b/dup.png"} {
		rm.addAsset(vaultpath.Normalize(path))
	}
	path, typ, ok := rm.lookupPath(vaultpath.Normalize("sub/image.png"))
	assertLookup(t, "asset lookupPath", path.String(), typ, ok, "Sub/IMAGE.PNG", linkmodel.NodeTypeAsset)
	// Assets resolve by path only with their extension.
	path, typ, ok = rm.lookupPath(vaultpath.Normalize("sub/image"))
	assertLookup(t, "asset lookupPath without extension", path.String(), typ, ok, "", "")
	if _, ok := rm.assetPathToID[vaultpath.Normalize("Sub/IMAGE.PNG")]; ok {
		t.Error("addAsset registered a node ID")
	}
	path, typ, ok = rm.lookupBasename(sourcePath, "LOGO.png")
	assertLookup(t, "root asset before rebuild", path.String(), typ, ok, "logo.png", linkmodel.NodeTypeAsset)

	rm.registerAsset(vaultpath.Normalize("Sub//IMAGE.PNG"), 1)
	rm.registerAsset(vaultpath.Normalize("a/dup.png"), 2)
	rm.registerAsset(vaultpath.Normalize("b/dup.png"), 3)
	if got, ok := rm.assetPathToID[vaultpath.Normalize("Sub/IMAGE.PNG")]; !ok || got != 1 {
		t.Errorf("assetPathToID[Sub/IMAGE.PNG] = %d, ok=%v; want 1", got, ok)
	}
	rm.rebuildAssetBasenameToPath()
	path, typ, ok = rm.lookupBasename(sourcePath, "image.png")
	assertLookup(t, "unique asset basename", path.String(), typ, ok, "Sub/IMAGE.PNG", linkmodel.NodeTypeAsset)
	path, typ, ok = rm.lookupBasename(sourcePath, "dup.png")
	assertLookup(t, "duplicate asset basename", path.String(), typ, ok, "", "")

	rm.removeAsset(vaultpath.Normalize("a/dup.png"))
	rm.removeAsset(vaultpath.Normalize("logo.png"))
	rm.rebuildAssetBasenameToPath()
	path, typ, ok = rm.lookupPath(vaultpath.Normalize("a/dup.png"))
	assertLookup(t, "removed asset lookupPath", path.String(), typ, ok, "", "")
	path, typ, ok = rm.lookupBasename(sourcePath, "dup.png")
	assertLookup(t, "remaining asset basename", path.String(), typ, ok, "b/dup.png", linkmodel.NodeTypeAsset)
	path, typ, ok = rm.lookupBasename(sourcePath, "logo.png")
	assertLookup(t, "removed root asset basename", path.String(), typ, ok, "", "")
	if _, ok := rm.assetPathToID[vaultpath.Normalize("a/dup.png")]; ok {
		t.Error("removed asset keeps its node ID")
	}
}

func testLogicalPaths(paths ...string) []vaultpath.Path {
	if paths == nil {
		return nil
	}
	result := make([]vaultpath.Path, len(paths))
	for i, path := range paths {
		result[i] = vaultpath.Normalize(path)
	}
	return result
}
