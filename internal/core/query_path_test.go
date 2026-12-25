package core

import (
	"strings"
	"testing"
)

func TestQueryBacklinksIncludePath(t *testing.T) {
	vault := copyBuiltVault(t, "vault_query_exclude")
	res, err := Query(vault, EntrySpec{File: "A.md"}, QueryOptions{
		Relations: []string{"backlinks"},
		Path:      []string{"daily/*"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Backlinks.Value()) != 1 {
		t.Fatalf("backlinks count = %d, want 1: %+v", len(res.Backlinks.Value()), res.Backlinks.Value())
	}
	if res.Backlinks.Value()[0].Path != "daily/D.md" {
		t.Errorf("backlinks[0].Path = %q, want daily/D.md", res.Backlinks.Value()[0].Path)
	}
}

func TestQueryOutgoingIncludePathKeepsPhantom(t *testing.T) {
	vault := copyBuiltVault(t, "vault_query_exclude")
	res, err := Query(vault, EntrySpec{File: "A.md"}, QueryOptions{
		Relations: []string{"outgoing"},
		Path:      []string{"daily/*"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	names := nodeNames(res.Outgoing.Value())
	expectContains(t, names, "D")
	expectContains(t, names, "Missing")
	for _, og := range res.Outgoing.Value() {
		if og.Path == "B.md" || og.Path == "C.md" {
			t.Errorf("outgoing should not contain %s with --path daily/*", og.Path)
		}
	}
}

func TestQueryTwoHopIncludePathFiltersTargetsNotRelations(t *testing.T) {
	vault := copyBuiltVault(t, "vault_query_exclude")
	res, err := Query(vault, EntrySpec{File: "A.md"}, QueryOptions{Relations: []string{FieldQueryTwoHop}, Path: []string{"daily/*"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range res.TwoHop.Value() {
		if target.Path != "daily/D.md" {
			t.Fatalf("target outside included path: %+v", target)
		}
	}
	if len(res.TwoHop.Value()) == 0 {
		t.Fatal("expected daily/D.md through an unfiltered relation")
	}
}

func TestQueryIncludePathWithHide(t *testing.T) {
	vault := copyBuiltVault(t, "vault_query_exclude")
	filter, err := NewQueryFilter(Config{}, QueryFilterOptions{Hide: ExcludeConfig{Paths: []string{"templates/*"}}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := Query(vault, EntrySpec{File: "A.md"}, QueryOptions{Relations: []string{FieldQueryBacklinks}, Path: []string{"daily/*", "templates/*"}, Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Backlinks.Value()) != 1 || res.Backlinks.Value()[0].Path != "daily/D.md" {
		t.Fatalf("backlinks = %+v", res.Backlinks.Value())
	}
}

func TestQueryIncludePathInvalidGlob(t *testing.T) {
	vault := t.TempDir()
	_, err := Query(vault, EntrySpec{File: "A.md"}, QueryOptions{
		Path: []string{"[abc]/*"},
	})
	if err == nil || !strings.Contains(err.Error(), "unsupported glob pattern") {
		t.Errorf("error = %v, want unsupported glob pattern", err)
	}
}
