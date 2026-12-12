package vaultpath_test

import (
	"testing"

	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestNormalizedPathAndKeys(t *testing.T) {
	path := vaultpath.Normalize("./sub/../Cafe\u0301.Draft.MD")
	if got := path.String(); got != "Café.Draft.MD" {
		t.Fatalf("path = %q", got)
	}
	if got := vaultpath.NoteName(path).String(); got != "café.draft" {
		t.Errorf("note name = %q", got)
	}
	if got := vaultpath.NoteName(vaultpath.Normalize("Draft.md.md")).String(); got != "draft.md" {
		t.Errorf("note name with repeated suffix = %q", got)
	}
	if got := vaultpath.NoteName(vaultpath.Normalize("Draft.pdf")).String(); got != "draft.pdf" {
		t.Errorf("note name with another extension = %q", got)
	}
	for key, want := range map[vaultpath.NodeKey]string{
		path.NoteKey():  "note:path:Café.Draft.MD",
		path.AssetKey(): "asset:path:Café.Draft.MD",
		vaultpath.TagName("#CAFE\u0301.Draft.MD"): "tag:name:#café.draft.md",
	} {
		if key.String() != want {
			t.Errorf("key = %q, want %q", key, want)
		}
		if got, err := key.Value(); err != nil || got != want {
			t.Errorf("SQL key = %q (%v), want %q", got, err, want)
		}
	}
	var stored vaultpath.Path
	if err := stored.Scan("./Cafe\u0301.Draft.MD"); err != nil || stored != path {
		t.Fatalf("read path = %q (%v), want %q", stored, err, path)
	}
	if got, err := stored.Value(); err != nil || got != "Café.Draft.MD" {
		t.Errorf("SQL path = %q (%v)", got, err)
	}
}

func TestNeedsLeadingSlash(t *testing.T) {
	if !vaultpath.NeedsLeadingSlash("Note") || vaultpath.NeedsLeadingSlash("dir/Note") ||
		vaultpath.NeedsLeadingSlash("/Note") {
		t.Fatal("only a bare vault path needs a leading slash to be written as a path-qualified wikilink")
	}
}

func TestBasenameLookupKeys(t *testing.T) {
	note := vaultpath.Normalize("docs/Cafe\u0301.v2.MD.md")
	asset := vaultpath.Normalize("images/Cafe\u0301.v2.MD")
	if got, want := vaultpath.NoteBasename(note), vaultpath.MatchNoteBasename("CAFÉ.v2.md"); got != want {
		t.Errorf("note basename = %q, want %q", got, want)
	}
	if got, want := vaultpath.AssetBasename(asset), vaultpath.MatchAssetBasename("CAFÉ.v2.md"); got != want {
		t.Errorf("asset basename = %q, want %q", got, want)
	}
	if got := vaultpath.MatchNoteBasename("CAFÉ.v2.md").String(); got != "café.v2.md" {
		t.Errorf("note lookup stripped a literal extension: %q", got)
	}
}
