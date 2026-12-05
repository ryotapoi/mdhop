package core

import "testing"

func assertLookup(t *testing.T, name string, path string, typ NodeType, ok bool, wantPath string, wantType NodeType) {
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
	rm.addNote(logicalPathOf("Sub/Note.MD"))

	for _, input := range []string{"Sub/Note.MD", "sub/note.md", "SUB/NOTE", "sub//note"} {
		path, typ, ok := rm.lookupPath(logicalPathOf(input))
		assertLookup(t, "lookupPath(logicalPathOf("+input+"))", path.normalized, typ, ok, "Sub/Note.MD", NodeTypeNote)
	}
	// Node IDs are registered only after the DB insert.
	if _, ok := rm.pathToID[logicalPathOf("Sub/Note.MD")]; ok {
		t.Error("addNote registered a node ID")
	}
	rm.registerNote(logicalPathOf("Sub//Note.MD"), 42)
	if got, ok := rm.pathToID[logicalPathOf("Sub/Note.MD")]; !ok || got != 42 {
		t.Errorf("pathToID[Sub/Note.MD] = %d, ok=%v; want 42", got, ok)
	}
}

func TestResolveMapsNoteBasenames(t *testing.T) {
	sourcePath := logicalPathOf("sub/Source.md")
	rm := newResolveMaps(nil, nil)
	for _, path := range []string{"Root.md", "sub/Unique.md", "sub/Dup.md", "other/Dup.md", "sub/Prior.md", "Prior.md", "sub/Extra.md"} {
		rm.addNote(logicalPathOf(path))
	}
	rm.registerNote(logicalPathOf("sub/Unique.md"), 1)
	rm.registerNote(logicalPathOf("sub/Dup.md"), 2)
	rm.registerNote(logicalPathOf("other/Dup.md"), 3)

	// Root files resolve immediately; unique subdirectory basenames need a rebuild.
	path, typ, ok := rm.lookupBasename(sourcePath, "root")
	assertLookup(t, "root before rebuild", path.normalized, typ, ok, "Root.md", NodeTypeNote)
	path, typ, ok = rm.lookupBasename(sourcePath, "unique")
	assertLookup(t, "unique before rebuild", path.normalized, typ, ok, "", "")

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
		assertLookup(t, "lookupBasename("+tt.target+")", path.normalized, typ, ok, tt.want, NodeTypeNote)
	}
	if !isAmbiguousBasenameLink("dup", rm) {
		t.Error("duplicate basename is not ambiguous")
	}
}

func TestResolveMapsRemoveNote(t *testing.T) {
	sourcePath := logicalPathOf("sub/Source.md")
	rm := newResolveMaps(testLogicalPaths("sub/A.md", "other/A.md", "B.md"), nil)
	rm.registerNote(logicalPathOf("sub/A.md"), 1)
	rm.registerNote(logicalPathOf("other/A.md"), 2)
	rm.registerNote(logicalPathOf("B.md"), 3)

	rm.removeNote(logicalPathOf("sub/A.md"))
	rm.removeNote(logicalPathOf("B.md"))
	rm.rebuildBasenameToPath(nil)

	for _, input := range []string{"sub/A.md", "sub/A", "B.md"} {
		path, typ, ok := rm.lookupPath(logicalPathOf(input))
		assertLookup(t, "removed lookupPath(logicalPathOf("+input+"))", path.normalized, typ, ok, "", "")
	}
	path, typ, ok := rm.lookupPath(logicalPathOf("other/a"))
	assertLookup(t, "remaining lookupPath", path.normalized, typ, ok, "other/A.md", NodeTypeNote)
	// The remaining duplicate becomes the unique basename target.
	path, typ, ok = rm.lookupBasename(sourcePath, "a")
	assertLookup(t, "remaining lookupBasename", path.normalized, typ, ok, "other/A.md", NodeTypeNote)
	path, typ, ok = rm.lookupBasename(sourcePath, "b")
	assertLookup(t, "removed root lookupBasename", path.normalized, typ, ok, "", "")
	if isAmbiguousBasenameLink("a", rm) {
		t.Error("basename still ambiguous after removing a duplicate")
	}
	if _, ok := rm.pathToID[logicalPathOf("sub/A.md")]; ok {
		t.Error("removed note keeps its node ID")
	}
}

func TestResolveMapsAssets(t *testing.T) {
	sourcePath := logicalPathOf("sub/Source.md")
	rm := newResolveMaps(nil, nil)
	for _, path := range []string{"Sub/IMAGE.PNG", "logo.png", "a/dup.png", "b/dup.png"} {
		rm.addAsset(logicalPathOf(path))
	}
	path, typ, ok := rm.lookupPath(logicalPathOf("sub/image.png"))
	assertLookup(t, "asset lookupPath", path.normalized, typ, ok, "Sub/IMAGE.PNG", NodeTypeAsset)
	// Assets resolve by path only with their extension.
	path, typ, ok = rm.lookupPath(logicalPathOf("sub/image"))
	assertLookup(t, "asset lookupPath without extension", path.normalized, typ, ok, "", "")
	if _, ok := rm.assetPathToID[logicalPathOf("Sub/IMAGE.PNG")]; ok {
		t.Error("addAsset registered a node ID")
	}
	path, typ, ok = rm.lookupBasename(sourcePath, "LOGO.png")
	assertLookup(t, "root asset before rebuild", path.normalized, typ, ok, "logo.png", NodeTypeAsset)

	rm.registerAsset(logicalPathOf("Sub//IMAGE.PNG"), 1)
	rm.registerAsset(logicalPathOf("a/dup.png"), 2)
	rm.registerAsset(logicalPathOf("b/dup.png"), 3)
	if got, ok := rm.assetPathToID[logicalPathOf("Sub/IMAGE.PNG")]; !ok || got != 1 {
		t.Errorf("assetPathToID[Sub/IMAGE.PNG] = %d, ok=%v; want 1", got, ok)
	}
	rm.rebuildAssetBasenameToPath()
	path, typ, ok = rm.lookupBasename(sourcePath, "image.png")
	assertLookup(t, "unique asset basename", path.normalized, typ, ok, "Sub/IMAGE.PNG", NodeTypeAsset)
	path, typ, ok = rm.lookupBasename(sourcePath, "dup.png")
	assertLookup(t, "duplicate asset basename", path.normalized, typ, ok, "", "")

	rm.removeAsset(logicalPathOf("a/dup.png"))
	rm.removeAsset(logicalPathOf("logo.png"))
	rm.rebuildAssetBasenameToPath()
	path, typ, ok = rm.lookupPath(logicalPathOf("a/dup.png"))
	assertLookup(t, "removed asset lookupPath", path.normalized, typ, ok, "", "")
	path, typ, ok = rm.lookupBasename(sourcePath, "dup.png")
	assertLookup(t, "remaining asset basename", path.normalized, typ, ok, "b/dup.png", NodeTypeAsset)
	path, typ, ok = rm.lookupBasename(sourcePath, "logo.png")
	assertLookup(t, "removed root asset basename", path.normalized, typ, ok, "", "")
	if _, ok := rm.assetPathToID[logicalPathOf("a/dup.png")]; ok {
		t.Error("removed asset keeps its node ID")
	}
}

func testLogicalPaths(paths ...string) []logicalPath {
	if paths == nil {
		return nil
	}
	result := make([]logicalPath, len(paths))
	for i, path := range paths {
		result[i] = logicalPathOf(path)
	}
	return result
}
