package core

import (
	"os"
	"path/filepath"
	"testing"
)

func setupExcludeVault(t *testing.T) string {
	t.Helper()
	vault := copyVaultForQuery(t, "vault_query_exclude")
	buildForQuery(t, vault)
	return vault
}

func TestQueryHideDirectTargets(t *testing.T) {
	vault := setupExcludeVault(t)
	filter, err := NewQueryFilter(Config{}, QueryFilterOptions{Hide: ExcludeConfig{Paths: []string{"daily/*"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, relation := range []string{FieldQueryBacklinks, FieldQueryOutgoing} {
		result, err := Query(vault, EntrySpec{File: "A.md"}, QueryOptions{Relations: []string{relation}, Filter: filter})
		if err != nil {
			t.Fatal(err)
		}
		nodes := result.Backlinks.Value()
		if relation == FieldQueryOutgoing {
			nodes = result.Outgoing.Value()
		}
		for _, node := range nodes {
			if node.Path == "daily/D.md" {
				t.Errorf("%s retained hidden target", relation)
			}
		}
	}
}

func TestQueryHideDoesNotHideEntry(t *testing.T) {
	vault := setupExcludeVault(t)
	filter, err := NewQueryFilter(Config{}, QueryFilterOptions{Hide: ExcludeConfig{Paths: []string{"daily/*"}}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := Query(vault, EntrySpec{File: "daily/D.md"}, QueryOptions{Relations: []string{FieldQueryBacklinks}, Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	if result.Entry.Path != "daily/D.md" {
		t.Fatalf("entry = %+v", result.Entry)
	}
}

func TestQueryFilterConfigIsExplicit(t *testing.T) {
	vault := setupExcludeVault(t)
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte("[query]\n[query.hide]\npaths = ['daily/*']\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	unfiltered, err := Query(vault, EntrySpec{File: "A.md"}, QueryOptions{Relations: []string{FieldQueryBacklinks}})
	if err != nil {
		t.Fatal(err)
	}
	foundDaily := false
	for _, node := range unfiltered.Backlinks.Value() {
		if node.Path == "daily/D.md" {
			foundDaily = true
		}
	}
	if !foundDaily {
		t.Fatal("core unexpectedly loaded query config")
	}
	cfg, err := LoadConfig(vault)
	if err != nil {
		t.Fatal(err)
	}
	filter, err := NewQueryFilter(cfg, QueryFilterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	filtered, err := Query(vault, EntrySpec{File: "A.md"}, QueryOptions{Relations: []string{FieldQueryBacklinks}, Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range filtered.Backlinks.Value() {
		if node.Path == "daily/D.md" {
			t.Fatal("explicit filter ignored")
		}
	}
}

func TestQueryExcludeKeepsPhantomVia(t *testing.T) {
	vault := newMoveVault(t, map[string]string{
		"entry.md":       "[[hidden/Note]] [[missing]]\n",
		"related.md":     "[[hidden/Note]] [[missing]]\n",
		"hidden/Note.md": "# Note\n",
	})
	filter, err := NewQueryFilter(Config{}, QueryFilterOptions{ViaExclude: ExcludeConfig{Paths: []string{"hidden/*"}}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Query(vault, EntrySpec{File: "entry.md"}, QueryOptions{Relations: []string{FieldQueryTwoHop}, Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.TwoHop.Value()) != 1 || got.TwoHop.Value()[0].Path != "related.md" {
		t.Fatalf("two-hop = %+v, want related.md", got.TwoHop.Value())
	}
	via := got.TwoHop.Value()[0].Relation
	if len(via) != 1 || via[0].Name != "missing" || via[0].Exists || via[0].Path != "" {
		t.Fatalf("via = %+v, want missing phantom", via)
	}
}
