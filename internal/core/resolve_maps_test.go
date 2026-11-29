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
	rm.addNote("Sub/Note.MD")

	for _, input := range []string{"Sub/Note.MD", "sub/note.md", "SUB/NOTE", "sub//note"} {
		path, typ, ok := rm.lookupPath(input)
		assertLookup(t, "lookupPath("+input+")", path, typ, ok, "Sub/Note.MD", NodeTypeNote)
	}
	// Node IDs are registered only after the DB insert.
	if _, ok := rm.pathToID["Sub/Note.MD"]; ok {
		t.Error("addNote registered a node ID")
	}
	rm.registerNote("Sub//Note.MD", 42)
	if got, ok := rm.pathToID["Sub/Note.MD"]; !ok || got != 42 {
		t.Errorf("pathToID[Sub/Note.MD] = %d, ok=%v; want 42", got, ok)
	}
}

func TestResolveMapsNoteBasenames(t *testing.T) {
	rm := newResolveMaps(nil, nil)
	for _, path := range []string{"Root.md", "sub/Unique.md", "sub/Dup.md", "other/Dup.md", "sub/Prior.md", "Prior.md", "sub/Extra.md"} {
		rm.addNote(path)
	}
	rm.registerNote("sub/Unique.md", 1)
	rm.registerNote("sub/Dup.md", 2)
	rm.registerNote("other/Dup.md", 3)

	// Root files resolve immediately; unique subdirectory basenames need a rebuild.
	path, typ, ok := rm.lookupBasename("root")
	assertLookup(t, "root before rebuild", path, typ, ok, "Root.md", NodeTypeNote)
	path, typ, ok = rm.lookupBasename("unique")
	assertLookup(t, "unique before rebuild", path, typ, ok, "", "")

	// Extra paths cover notes whose node IDs are not registered yet.
	rm.rebuildBasenameToPath([]string{"sub/Extra.md"})
	for _, tt := range []struct{ target, want string }{
		{"UNIQUE", "sub/Unique.md"},
		{"extra", "sub/Extra.md"},
		{"Root", "Root.md"},
		{"dup", ""},
		{"prior", "Prior.md"},
	} {
		path, typ, ok := rm.lookupBasename(tt.target)
		assertLookup(t, "lookupBasename("+tt.target+")", path, typ, ok, tt.want, NodeTypeNote)
	}
	if !isAmbiguousBasenameLink("dup", rm) {
		t.Error("duplicate basename is not ambiguous")
	}
}

func TestResolveMapsRemoveNote(t *testing.T) {
	rm := newResolveMaps([]string{"sub/A.md", "other/A.md", "B.md"}, nil)
	rm.registerNote("sub/A.md", 1)
	rm.registerNote("other/A.md", 2)
	rm.registerNote("B.md", 3)

	rm.removeNote("sub/A.md")
	rm.removeNote("B.md")
	rm.rebuildBasenameToPath(nil)

	for _, input := range []string{"sub/A.md", "sub/A", "B.md"} {
		path, typ, ok := rm.lookupPath(input)
		assertLookup(t, "removed lookupPath("+input+")", path, typ, ok, "", "")
	}
	path, typ, ok := rm.lookupPath("other/a")
	assertLookup(t, "remaining lookupPath", path, typ, ok, "other/A.md", NodeTypeNote)
	// The remaining duplicate becomes the unique basename target.
	path, typ, ok = rm.lookupBasename("a")
	assertLookup(t, "remaining lookupBasename", path, typ, ok, "other/A.md", NodeTypeNote)
	path, typ, ok = rm.lookupBasename("b")
	assertLookup(t, "removed root lookupBasename", path, typ, ok, "", "")
	if isAmbiguousBasenameLink("a", rm) {
		t.Error("basename still ambiguous after removing a duplicate")
	}
	if _, ok := rm.pathToID["sub/A.md"]; ok {
		t.Error("removed note keeps its node ID")
	}
}

func TestResolveMapsAssets(t *testing.T) {
	rm := newResolveMaps(nil, nil)
	for _, path := range []string{"Sub/IMAGE.PNG", "logo.png", "a/dup.png", "b/dup.png"} {
		rm.addAsset(path)
	}
	path, typ, ok := rm.lookupPath("sub/image.png")
	assertLookup(t, "asset lookupPath", path, typ, ok, "Sub/IMAGE.PNG", NodeTypeAsset)
	// Assets resolve by path only with their extension.
	path, typ, ok = rm.lookupPath("sub/image")
	assertLookup(t, "asset lookupPath without extension", path, typ, ok, "", "")
	if _, ok := rm.assetPathToID["Sub/IMAGE.PNG"]; ok {
		t.Error("addAsset registered a node ID")
	}
	path, typ, ok = rm.lookupBasename("LOGO.png")
	assertLookup(t, "root asset before rebuild", path, typ, ok, "logo.png", NodeTypeAsset)

	rm.registerAsset("Sub//IMAGE.PNG", 1)
	rm.registerAsset("a/dup.png", 2)
	rm.registerAsset("b/dup.png", 3)
	if got, ok := rm.assetPathToID["Sub/IMAGE.PNG"]; !ok || got != 1 {
		t.Errorf("assetPathToID[Sub/IMAGE.PNG] = %d, ok=%v; want 1", got, ok)
	}
	rm.rebuildAssetBasenameToPath()
	path, typ, ok = rm.lookupBasename("image.png")
	assertLookup(t, "unique asset basename", path, typ, ok, "Sub/IMAGE.PNG", NodeTypeAsset)
	path, typ, ok = rm.lookupBasename("dup.png")
	assertLookup(t, "duplicate asset basename", path, typ, ok, "", "")

	rm.removeAsset("a/dup.png")
	rm.removeAsset("logo.png")
	rm.rebuildAssetBasenameToPath()
	path, typ, ok = rm.lookupPath("a/dup.png")
	assertLookup(t, "removed asset lookupPath", path, typ, ok, "", "")
	path, typ, ok = rm.lookupBasename("dup.png")
	assertLookup(t, "remaining asset basename", path, typ, ok, "b/dup.png", NodeTypeAsset)
	path, typ, ok = rm.lookupBasename("logo.png")
	assertLookup(t, "removed root asset basename", path, typ, ok, "", "")
	if _, ok := rm.assetPathToID["a/dup.png"]; ok {
		t.Error("removed asset keeps its node ID")
	}
}
