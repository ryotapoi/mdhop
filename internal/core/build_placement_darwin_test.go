package core

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const testPlatformReasonMisdirectedGetPath = "the build regression overlays the Darwin F_GETPATH response"

func TestBuildRejectsMisdirectedConfigEntryName(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	diskDir := filepath.Join(root, "internal", "disk")
	source := filepath.Join(diskDir, "build_placement_darwin.go")
	temp := t.TempDir()
	redirect := filepath.Join(temp, filepath.Base(source))
	if err := os.WriteFile(redirect, existingEntryLookupForOverlay(t, source), 0o600); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(temp, "existing_entry_name_fixture.go")
	if err := os.WriteFile(fixture, []byte(misdirectedGetPathFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	overlay, err := json.Marshal(struct{ Replace map[string]string }{Replace: map[string]string{
		source: redirect,
		filepath.Join(diskDir, filepath.Base(fixture)): fixture,
	}})
	if err != nil {
		t.Fatal(err)
	}
	overlayPath := filepath.Join(temp, "overlay.json")
	if err := os.WriteFile(overlayPath, overlay, 0o600); err != nil {
		t.Fatal(err)
	}

	const matchingTest = "TestBuildRejectsAlternateConfigSpellings/combining-marks"
	cmd := exec.CommandContext(t.Context(), "go", "test",
		"-overlay", overlayPath, "-run", "^TestBuildRejectsAlternateConfigSpellings$/^combining-marks$", "-count=1", "-v", "./internal/core")
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build test with a misdirected F_GETPATH response: %v\n%s", err, output)
	}
	if strings.Contains(string(output), "--- SKIP: "+matchingTest+" ") {
		t.Skip("filesystem distinguishes combining-mark spellings in the build fixture")
	}
	if !strings.Contains(string(output), "--- PASS: "+matchingTest+" ") {
		t.Fatalf("build test did not run with the redirected response\n%s", output)
	}
	t.Logf("%s", output)
}

func existingEntryLookupForOverlay(t *testing.T, source string) []byte {
	t.Helper()
	content, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	positions := token.NewFileSet()
	file, err := parser.ParseFile(positions, source, content, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if ok && function.Recv == nil && function.Name.Name == "ExistingEntryName" {
			start := positions.PositionFor(function.Name.Pos(), false).Offset
			end := positions.PositionFor(function.Name.End(), false).Offset
			renamed := append([]byte{}, content[:start]...)
			renamed = append(renamed, "originalExistingEntryName"...)
			return append(renamed, content[end:]...)
		}
	}
	t.Fatal("cannot locate the Darwin ExistingEntryName boundary")
	return nil
}

const misdirectedGetPathFixture = `package disk

import "os"

func ExistingEntryName(path Path) string {
	sibling := Join(Dir(path), "other.toml")
	selected, selectedErr := Lstat(path)
	competing, competingErr := Lstat(sibling)
	if selectedErr == nil && competingErr == nil && os.SameFile(selected, competing) {
		return Base(sibling)
	}
	return originalExistingEntryName(path)
}
`
