package core

import (
	"testing"
)

func TestStats_Full(t *testing.T) {
	vault := copyBuiltVault(t, "vault_build_full")

	result, err := Stats(vault, StatsOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.NotesTotal != 3 {
		t.Errorf("notes_total = %d, want 3", result.NotesTotal)
	}
	if result.NotesExists != 3 {
		t.Errorf("notes_exists = %d, want 3", result.NotesExists)
	}
	if result.TagsTotal != 6 {
		t.Errorf("tags_total = %d, want 6", result.TagsTotal)
	}
	if result.PhantomsTotal != 2 {
		t.Errorf("phantoms_total = %d, want 2", result.PhantomsTotal)
	}
	if result.EdgesTotal != 20 {
		t.Errorf("edges_total = %d, want 20", result.EdgesTotal)
	}
}

func TestStats_FieldsFilter(t *testing.T) {
	vault := copyBuiltVault(t, "vault_build_full")

	result, err := Stats(vault, StatsOptions{Fields: []string{"notes_total", "tags_total"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.NotesTotal != 3 {
		t.Errorf("notes_total = %d, want 3", result.NotesTotal)
	}
	if result.TagsTotal != 6 {
		t.Errorf("tags_total = %d, want 6", result.TagsTotal)
	}
	if result.NotesExists != 0 {
		t.Errorf("notes_exists = %d, want 0 (not requested)", result.NotesExists)
	}
	if result.EdgesTotal != 0 {
		t.Errorf("edges_total = %d, want 0 (not requested)", result.EdgesTotal)
	}
	if result.PhantomsTotal != 0 {
		t.Errorf("phantoms_total = %d, want 0 (not requested)", result.PhantomsTotal)
	}
}
