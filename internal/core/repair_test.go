package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepairBasic(t *testing.T) {
	vault := copyVault(t, "vault_repair")

	result, err := Repair(vault, RepairOptions{})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}

	// X has 1 candidate (existing/X.md) → 3 edges rewritten (A.md×2 + sub/B.md×1).
	// Y has 0 candidates → 1 edge rewritten (A.md).
	// M has 2 candidates → 1 edge skipped (A.md).
	if len(result.Rewritten) != 4 {
		t.Errorf("Rewritten count = %d, want 4", len(result.Rewritten))
		for _, r := range result.Rewritten {
			t.Logf("  %s: %s → %s", r.File, r.OldLink, r.NewLink)
		}
	}
	if len(result.Skipped) != 1 {
		t.Fatalf("Skipped count = %d, want 1", len(result.Skipped))
	}

	s := result.Skipped[0]
	if s.File != "A.md" {
		t.Errorf("Skipped file = %q, want A.md", s.File)
	}
	if s.RawLink != "[[old/M]]" {
		t.Errorf("Skipped rawLink = %q, want [[old/M]]", s.RawLink)
	}
	if s.Basename != "M" {
		t.Errorf("Skipped basename = %q, want M", s.Basename)
	}
	if len(s.Candidates) != 2 {
		t.Errorf("Skipped candidates count = %d, want 2", len(s.Candidates))
	}
	// Candidates should be sorted.
	if len(s.Candidates) >= 2 {
		if s.Candidates[0] != "dir1/M.md" || s.Candidates[1] != "dir2/M.md" {
			t.Errorf("Skipped candidates = %v, want [dir1/M.md dir2/M.md]", s.Candidates)
		}
	}

	// Verify A.md disk content.
	content, err := os.ReadFile(filepath.Join(vault, "A.md"))
	if err != nil {
		t.Fatalf("read A.md: %v", err)
	}
	got := string(content)

	// [[old/path/X]] → [[X]]
	if !strings.Contains(got, "[[X]]") {
		t.Errorf("A.md should contain [[X]], got:\n%s", got)
	}
	// Markdown repair names the chosen real target explicitly.
	if !strings.Contains(got, "[text](/existing/X.md)") {
		t.Errorf("A.md should contain [text](/existing/X.md), got:\n%s", got)
	}
	// [[missing/Y]] → [[Y]]
	if !strings.Contains(got, "[[Y]]") {
		t.Errorf("A.md should contain [[Y]], got:\n%s", got)
	}
	// [[old/M]] should NOT be rewritten (multiple candidates).
	if !strings.Contains(got, "[[old/M]]") {
		t.Errorf("A.md should still contain [[old/M]], got:\n%s", got)
	}

	// Verify sub/B.md disk content: subpath preserved.
	contentB, err := os.ReadFile(filepath.Join(vault, "sub/B.md"))
	if err != nil {
		t.Fatalf("read sub/B.md: %v", err)
	}
	gotB := string(contentB)
	// [[broken/path/X#Heading]] → [[X#Heading]]
	if !strings.Contains(gotB, "[[X#Heading]]") {
		t.Errorf("sub/B.md should contain [[X#Heading]], got:\n%s", gotB)
	}
}

func TestRepairMarkdownPathUnicodeBasename(t *testing.T) {
	vault := t.TempDir()
	writeVaultFile(t, vault, "source.md", "[note](missing/Cafe\u0301.v2.md)\n")
	writeVaultFile(t, vault, "actual/Café.v2.md", "# Café\n")

	result, err := Repair(vault, RepairOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := RewrittenLink{
		File:    "source.md",
		OldLink: "[note](missing/Cafe\u0301.v2.md)",
		NewLink: "[note](/actual/Café.v2.md)",
	}
	if len(result.Rewritten) != 1 || result.Rewritten[0] != want || len(result.Skipped) != 0 {
		t.Fatalf("repair = %+v, want one rewrite %+v", result, want)
	}
	content, err := os.ReadFile(filepath.Join(vault, "source.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != want.NewLink+"\n" {
		t.Errorf("source = %q, want %q", content, want.NewLink+"\n")
	}
}

func TestRepairPathFilterDryRun(t *testing.T) {
	vault := copyVault(t, "vault_repair")
	origB, err := os.ReadFile(filepath.Join(vault, "sub/B.md"))
	if err != nil {
		t.Fatalf("read sub/B.md: %v", err)
	}

	result, err := Repair(vault, RepairOptions{DryRun: true, Path: []string{"sub/*"}})
	if err != nil {
		t.Fatalf("repair dry-run: %v", err)
	}
	if len(result.Rewritten) != 1 {
		t.Fatalf("Rewritten count = %d, want 1: %+v", len(result.Rewritten), result.Rewritten)
	}
	if result.Rewritten[0].File != "sub/B.md" {
		t.Fatalf("rewritten file = %q, want sub/B.md", result.Rewritten[0].File)
	}
	if len(result.Skipped) != 0 {
		t.Fatalf("Skipped = %+v, want none outside filtered source notes", result.Skipped)
	}
	afterB, err := os.ReadFile(filepath.Join(vault, "sub/B.md"))
	if err != nil {
		t.Fatalf("read sub/B.md after dry-run: %v", err)
	}
	if string(afterB) != string(origB) {
		t.Fatalf("sub/B.md was modified during dry-run:\n%s", afterB)
	}
}

func TestRepairExcludeFilterLeavesSourceUntouched(t *testing.T) {
	vault := copyVault(t, "vault_repair")
	origA, err := os.ReadFile(filepath.Join(vault, "A.md"))
	if err != nil {
		t.Fatalf("read A.md: %v", err)
	}

	result, err := Repair(vault, RepairOptions{Exclude: []string{"A.md"}})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if len(result.Rewritten) != 1 {
		t.Fatalf("Rewritten count = %d, want 1: %+v", len(result.Rewritten), result.Rewritten)
	}
	if result.Rewritten[0].File != "sub/B.md" {
		t.Fatalf("rewritten file = %q, want sub/B.md", result.Rewritten[0].File)
	}

	afterA, err := os.ReadFile(filepath.Join(vault, "A.md"))
	if err != nil {
		t.Fatalf("read A.md after repair: %v", err)
	}
	if string(afterA) != string(origA) {
		t.Fatalf("A.md changed despite exclude filter:\n%s", afterA)
	}

	contentB, err := os.ReadFile(filepath.Join(vault, "sub/B.md"))
	if err != nil {
		t.Fatalf("read sub/B.md: %v", err)
	}
	if !strings.Contains(string(contentB), "[[X#Heading]]") {
		t.Fatalf("sub/B.md was not repaired:\n%s", contentB)
	}
}

func TestRepairNoBrokenLinks(t *testing.T) {
	vault := t.TempDir()
	content := "[[sub/B]]\n[b](sub/B.md)\n[[./sub/B#H]]\n[[B]]\n"
	for name, body := range map[string]string{"A.md": content, "sub/B.md": "# B\n"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(vault, name)), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(vault, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	result, err := Repair(vault, RepairOptions{})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if len(result.Rewritten) != 0 {
		t.Errorf("Rewritten = %+v, want none for resolvable path links", result.Rewritten)
	}
	if len(result.Skipped) != 0 {
		t.Errorf("Skipped = %+v, want none", result.Skipped)
	}
	if got := string(mustReadFile(t, filepath.Join(vault, "A.md"))); got != content {
		t.Errorf("A.md = %q, want unchanged %q", got, content)
	}
}

func TestRepairFrontmatterWikilinkUntouched(t *testing.T) {
	vault := t.TempDir()
	content := "---\nrelated: \"[[missing/Target]]\"\n---\n\n[[missing/Target]]\n"
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte(content), 0644); err != nil {
		t.Fatalf("write A.md: %v", err)
	}

	result, err := Repair(vault, RepairOptions{})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if len(result.Rewritten) != 1 {
		t.Fatalf("Rewritten count = %d, want 1: %+v", len(result.Rewritten), result.Rewritten)
	}
	if result.Rewritten[0].OldLink != "[[missing/Target]]" || result.Rewritten[0].NewLink != "[[Target]]" {
		t.Fatalf("unexpected rewrite: %+v", result.Rewritten[0])
	}

	gotBytes, err := os.ReadFile(filepath.Join(vault, "A.md"))
	if err != nil {
		t.Fatalf("read A.md: %v", err)
	}
	got := string(gotBytes)
	want := "---\nrelated: \"[[missing/Target]]\"\n---\n\n[[Target]]\n"
	if got != want {
		t.Fatalf("repaired content = %q, want %q", got, want)
	}
}

func TestRepairExcludedFileUntouched(t *testing.T) {
	vault := copyVault(t, "vault_repair")

	// Create a file that exists on disk but is excluded by build config.
	excludeDir := filepath.Join(vault, "excluded")
	if err := os.MkdirAll(excludeDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(excludeDir, "Z.md"), []byte("# Z\n"), 0o644); err != nil {
		t.Fatalf("write Z.md: %v", err)
	}

	// Create a file linking to the excluded path.
	if err := os.WriteFile(filepath.Join(vault, "E.md"), []byte("[[excluded/Z]]\n"), 0o644); err != nil {
		t.Fatalf("write E.md: %v", err)
	}

	// Create mdhop.toml to exclude the directory.
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), []byte("[build]\nexclude_paths = ['excluded/*']\n"), 0o644); err != nil {
		t.Fatalf("write mdhop.toml: %v", err)
	}

	result, err := Repair(vault, RepairOptions{})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}

	// [[excluded/Z]] points to a broken path, but excluded/Z.md exists on disk.
	// Repair should NOT rewrite this link.
	for _, r := range result.Rewritten {
		if r.OldLink == "[[excluded/Z]]" {
			t.Errorf("excluded file link should not be rewritten, got: %s → %s", r.OldLink, r.NewLink)
		}
	}

	content, err := os.ReadFile(filepath.Join(vault, "E.md"))
	if err != nil {
		t.Fatalf("read E.md: %v", err)
	}
	if !strings.Contains(string(content), "[[excluded/Z]]") {
		t.Errorf("E.md should still contain [[excluded/Z]], got: %s", content)
	}
}

func TestRepairVaultEscapeRelative(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[[../../NoCandidate]]\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	result, err := Repair(vault, RepairOptions{})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}

	if len(result.Rewritten) != 1 {
		t.Fatalf("Rewritten count = %d, want 1", len(result.Rewritten))
	}
	r := result.Rewritten[0]
	if r.OldLink != "[[../../NoCandidate]]" || r.NewLink != "[[NoCandidate]]" {
		t.Errorf("got %s → %s, want [[../../NoCandidate]] → [[NoCandidate]]", r.OldLink, r.NewLink)
	}

	content, err := os.ReadFile(filepath.Join(vault, "A.md"))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(content), "[[NoCandidate]]") {
		t.Errorf("A.md should contain [[NoCandidate]], got: %s", content)
	}
}

func TestRepairVaultEscapePathTraversal(t *testing.T) {
	vault := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// sub/../../X = ../X → escapes vault when source is sub/A.md
	if err := os.WriteFile(filepath.Join(vault, "sub", "A.md"), []byte("[[sub/../../NoCandidate2]]\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	result, err := Repair(vault, RepairOptions{})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}

	if len(result.Rewritten) != 1 {
		t.Fatalf("Rewritten count = %d, want 1", len(result.Rewritten))
	}
	r := result.Rewritten[0]
	if r.NewLink != "[[NoCandidate2]]" {
		t.Errorf("got new = %s, want [[NoCandidate2]]", r.NewLink)
	}
}

func TestRepairVaultEscapeAbsolutePrefix(t *testing.T) {
	vault := t.TempDir()
	// /../../outside.md → pathEscapesVault
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[text](/../../outside.md)\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	result, err := Repair(vault, RepairOptions{})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}

	if len(result.Rewritten) != 1 {
		t.Fatalf("Rewritten count = %d, want 1", len(result.Rewritten))
	}
	r := result.Rewritten[0]
	// normalizeBasename strips .md, filepath.Base("../../outside") = "outside", rewriteRawLink("outside.md") → "outside.md"
	if r.NewLink != "[text](/outside.md)" {
		t.Errorf("got new = %s, want [text](/outside.md)", r.NewLink)
	}
}

func TestRepairVaultEscapeMultipleCandidates(t *testing.T) {
	vault := t.TempDir()
	// Create 2 candidates for "X" in vault.
	if err := os.MkdirAll(filepath.Join(vault, "d1"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(vault, "d2"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "d1", "X.md"), []byte("# X1\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "d2", "X.md"), []byte("# X2\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	// Escape link pointing to X with 2+ candidates → should still be basename-ified (escape resolution priority).
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[[../../X]]\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	result, err := Repair(vault, RepairOptions{})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}

	// Should be rewritten, NOT skipped (escape resolution takes priority).
	if len(result.Rewritten) != 1 {
		t.Errorf("Rewritten count = %d, want 1", len(result.Rewritten))
	}
	if len(result.Skipped) != 0 {
		t.Errorf("Skipped count = %d, want 0", len(result.Skipped))
	}

	content, err := os.ReadFile(filepath.Join(vault, "A.md"))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(content), "[[X]]") {
		t.Errorf("A.md should contain [[X]], got: %s", content)
	}
}

func TestRepairNonMdExtension(t *testing.T) {
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[[old/path/img.png]]\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	result, err := Repair(vault, RepairOptions{})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}

	if len(result.Rewritten) != 1 {
		t.Fatalf("Rewritten count = %d, want 1", len(result.Rewritten))
	}
	r := result.Rewritten[0]
	if r.NewLink != "[[img.png]]" {
		t.Errorf("got new = %s, want [[img.png]]", r.NewLink)
	}
}

func TestRepairDotInBasename(t *testing.T) {
	vault := t.TempDir()
	// Create a file with dot in basename.
	if err := os.WriteFile(filepath.Join(vault, "Note.v1.md"), []byte("# Note v1\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vault, "A.md"), []byte("[[old/path/Note.v1]]\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	result, err := Repair(vault, RepairOptions{})
	if err != nil {
		t.Fatalf("repair: %v", err)
	}

	if len(result.Rewritten) != 1 {
		t.Fatalf("Rewritten count = %d, want 1", len(result.Rewritten))
	}
	r := result.Rewritten[0]
	// .v1 should NOT be stripped as extension.
	if r.NewLink != "[[Note.v1]]" {
		t.Errorf("got new = %s, want [[Note.v1]]", r.NewLink)
	}

	content, err := os.ReadFile(filepath.Join(vault, "A.md"))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(content), "[[Note.v1]]") {
		t.Errorf("A.md should contain [[Note.v1]], got: %s", content)
	}
}
