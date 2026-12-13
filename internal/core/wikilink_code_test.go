package core

import (
	"errors"
	"testing"
)

func TestMoveWikilinkWithCode(t *testing.T) {
	const suffix = "#Run `make test`"
	const tableSuffix = "#Run `a\\|#]]`\\|`表示]]`"
	const table = "\n| Link |\n| --- |\n"
	const ignored = "`[[Old]]`\n"
	content := ignored + "[[Old" + suffix + "]]\n" + table + "| ![[Old" + tableSuffix + "]] |\n"
	vault := newStrictMoveVault(t, map[string]string{"Source.md": content})
	writeVaultFile(t, vault, "Old.md", "# Run `make test`\n")
	if _, err := buildStrict(vault); err != nil {
		t.Fatal(err)
	}
	if _, err := runMutationMove(t, vault, MoveOptions{From: "Old.md", To: "New.md"}); err != nil {
		t.Fatal(err)
	}
	want := ignored + "[[New" + suffix + "]]\n" + table + "| ![[New" + tableSuffix + "]] |\n"
	if got := readVaultFile(t, vault, "Source.md"); got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

func TestConvertWikilinkWithCode(t *testing.T) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "Source.md", "[[B|`code`]]\n![[B|`a|#]]`]]\n")
	writeVaultFile(t, vault, "B.md", "# B\n")
	if _, err := Convert(vault, ConvertOptions{ToFormat: "markdown"}); err != nil {
		t.Fatal(err)
	}
	if got, want := readVaultFile(t, vault, "Source.md"), "[`code`](/B.md)\n![`a|#]]`](/B.md)\n"; got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

func TestQueryResolveWikilinkWithCode(t *testing.T) {
	const raw = "[[B#Run `make test`|`code`]]"
	vault := locationVault(t, map[string]string{"Source.md": "# Source\n前 " + raw + "\n", "B.md": "# Run `make test`\n"})
	result, err := Query(vault, EntrySpec{File: "B.md"}, QueryOptions{Relations: []string{FieldQueryBacklinks}, IncludeLocation: true})
	if err != nil {
		t.Fatal(err)
	}
	node := previewNode(t, result.Backlinks.Value(), "Source.md")
	assertLocation(t, node, raw, loc(2, 3, 2, 3+len(raw)))
	resolved, err := ResolveAtLine(vault, node.Path, node.RawLink, node.Location.Start.Line)
	if err != nil || resolved.Path != "B.md" || resolved.Subpath != "#Run `make test`" {
		t.Fatalf("resolve = %+v, %v", resolved, err)
	}
	if _, err := ResolveAtLine(vault, node.Path, node.RawLink, node.Location.Start.Line-1); !errors.Is(err, ErrLinkNotFound) {
		t.Fatalf("resolve on a different line = %v", err)
	}
}

func TestMoveKeepsWikilinkAssetInURIAutolink(t *testing.T) {
	const raw = "[[`Q.png|`shown]]"
	const source = "<https://example.org/" + raw + ">\n"
	vault := newMoveVault(t, map[string]string{"Source.md": source, "Old.md": "# Old\n", "`Q.png": "asset"})
	if _, err := runMutationMove(t, vault, MoveOptions{From: "Old.md", To: "New.md"}); err != nil {
		t.Fatal(err)
	}
	if got := readVaultFile(t, vault, "Source.md"); got != source {
		t.Fatalf("body = %q, want %q", got, source)
	}
	resolved, err := ResolveAtLine(vault, "Source.md", raw, 1)
	if err != nil || resolved.Path != "`Q.png" {
		t.Fatalf("resolve = %+v, %v", resolved, err)
	}
}

func TestConvertWikilinkInURIAutolink(t *testing.T) {
	const raw = "[[B#`x|y`|shown]]"
	const uri = "<https://example.org/" + raw + ">"
	vault := newMoveVault(t, map[string]string{"Source.md": uri + "\n" + raw + " " + uri + "\n", "B.md": "# B\n"})
	resolved, err := ResolveAtLine(vault, "Source.md", raw, 1)
	if err != nil || resolved.Path != "B.md" || resolved.Subpath != "#`x" {
		t.Fatalf("resolve = %+v, %v", resolved, err)
	}
	if _, err := Convert(vault, ConvertOptions{ToFormat: "markdown"}); err != nil {
		t.Fatal(err)
	}
	const convertedURI = "<https://example.org/[y`|shown](/B.md#%60x)>"
	if got, want := readVaultFile(t, vault, "Source.md"), convertedURI+"\n[shown](/B.md#%60x%7Cy%60) "+convertedURI+"\n"; got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}
