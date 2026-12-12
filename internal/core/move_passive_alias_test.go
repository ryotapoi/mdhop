package core

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestMoveTemplateNearestConsidersUnwrittenSharedOrigin(t *testing.T) {
	const source = "old/Alias.md"
	const destination = "old/new/Alias.md"
	const original = "[t](T.md#part \"Title\")\n"
	const expected = "[t](/old/T.md#part \"Title\")\n"
	vault := t.TempDir()
	writeVaultFile(t, vault, "old/Real.md", original)
	writeVaultFile(t, vault, "old/T.md", "# part\n")
	if err := os.Symlink(filepath.Join(vault, "old", "Real.md"), filepath.Join(vault, source)); err != nil {
		t.Fatal(err)
	}
	mode := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, false, &mode, nil); err != nil {
		t.Fatal(err)
	}
	before := mustReadFile(t, dbPath(vault))
	opts := MoveTemplateOptions{From: source, Template: destination}
	preview, err := PlanMoveTemplate(vault, opts)
	if err != nil {
		t.Fatal(err)
	}
	if readVaultFile(t, vault, "old/Real.md") != original || !bytes.Equal(before, mustReadFile(t, dbPath(vault))) {
		t.Fatal("preview changed shared file contents or the index")
	}
	assertPathAbsent(t, filepath.Join(vault, destination))
	result, err := runMutationMoveTemplate(t, vault, opts)
	if err != nil || !reflect.DeepEqual(result.Moved, preview.Moved) {
		t.Fatalf("preview = %+v, execution = %+v (%v)", preview, result, err)
	}
	for _, path := range []string{"old/Real.md", destination} {
		if got := readVaultFile(t, vault, path); got != expected {
			t.Fatalf("shared contents at %s = %q, want %q", path, got, expected)
		}
		link, err := ResolveAtLine(vault, path, strings.TrimSpace(expected), 1)
		if err != nil || link.Path != "old/T.md" || link.Subpath != "#part" {
			t.Fatalf("link at %s = %+v (%v)", path, link, err)
		}
	}
	full := Locations{DBPath: filepath.Join(t.TempDir(), "full.sqlite")}
	if _, err := BuildWithMode(vault, true, &mode, nil, full); err != nil {
		t.Fatal(err)
	}
	if got, want := buildSemantics(t, dbPath(vault)), buildSemantics(t, full.DBPath); !reflect.DeepEqual(got, want) {
		t.Fatalf("shared move index = %v, full build = %v", got, want)
	}
}
