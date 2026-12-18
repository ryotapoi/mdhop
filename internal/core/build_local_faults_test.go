package core

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func denyBuildTestPath(t *testing.T, path string, directory bool) {
	t.Helper()
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(path, before.Mode()); err != nil {
			t.Error(err)
		}
	})
	if directory {
		_, err = os.ReadDir(path)
	} else {
		_, err = os.ReadFile(path)
	}
	if err == nil {
		t.Skip("test user can read chmod 000 paths")
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("denied reading %s: %v", path, err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if signatureOf(after) != signatureOf(before) {
		t.Fatal("chmod changed indexed signature")
	}
	t.Logf("confirmed OS denied read: %s", path)
}

func requireBuildSkips(t *testing.T, result *BuildResult, paths ...string) {
	t.Helper()
	var got []string
	for _, skip := range result.Skipped {
		if skip.Reason == "" {
			t.Errorf("missing reason for %q", skip.Path)
		}
		got = append(got, skip.Path)
	}
	if !slices.Equal(got, paths) {
		t.Fatalf("skipped = %v, want paths %v", result.Skipped, paths)
	}
}

func sameBuildDB(t *testing.T, path string, before os.FileInfo) {
	t.Helper()
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Fatalf("unexpected replacement of %s", path)
	}
}

func TestBuildLocalFaults(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			testBuildLocalFaults(t, mode)
		})
	}
}

func testBuildLocalFaults(t *testing.T, mode linkmodel.WikilinkMode) {
	vault, index, targets := t.TempDir(), t.TempDir(), t.TempDir()
	locations := Locations{DBPath: filepath.Join(index, string(mode)+".sqlite")}
	strict := Locations{DBPath: filepath.Join(index, "strict.sqlite")}
	build := func(full bool) *BuildResult {
		t.Helper()
		result, err := BuildWithMode(vault, full, &mode, nil, locations)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	buildTestWrite(t, vault, "mdhop.toml", "[build]\nexclude_paths = ['mdhop.toml']\n[meta.types]\nrank = 'number'\n")
	buildTestWrite(t, vault, "Keep.md", "---\nrank: invalid\n---\nkeep\n")
	if _, err := buildStrict(vault, strict); err != nil {
		t.Fatal(err)
	}
	strictBefore, err := os.Stat(strict.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	buildTestWrite(t, vault, "closed/Hidden.md", "hidden")
	buildTestWrite(t, vault, "closed/hidden.png", "hidden")
	denyBuildTestPath(t, filepath.Join(vault, "closed"), true)
	for path, target := range map[string]string{
		"Broken.md":    filepath.Join(targets, "Missing.md"),
		"broken.png":   filepath.Join(targets, "missing.png"),
		"Directory.md": targets,
	} {
		if err := os.Symlink(target, filepath.Join(vault, path)); err != nil {
			t.Fatal(err)
		}
	}
	result := build(false)
	requireBuildSkips(t, result, "Broken.md", "Directory.md", "broken.png", "closed/")
	if len(result.Warnings) != 1 || result.Warnings[0].Path != "Keep.md" {
		t.Fatalf("metadata warnings = %v", result.Warnings)
	}
	db := openTestDB(t, locations.DBPath)
	var files int
	var path, warnings string
	err = db.QueryRow("SELECT count(*), min(path), min(warnings) FROM build_files").Scan(&files, &path, &warnings)
	db.Close()
	if err != nil || files != 1 || path != "Keep.md" || !strings.Contains(warnings, "rank") {
		t.Fatalf("persisted build files = %d, %q, %q, %v", files, path, warnings, err)
	}
	if _, err := BuildFull(vault, strict); err == nil {
		t.Fatal("strict accepted unavailable inputs")
	}
	sameBuildDB(t, strict.DBPath, strictBefore)
	requireBuildSkips(t, build(true), "Broken.md", "Directory.md", "broken.png", "closed/")
	before, err := os.Stat(locations.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(vault, "Directory.md")); err != nil {
		t.Fatal(err)
	}
	requireBuildSkips(t, build(false), "Broken.md", "broken.png", "closed/")
	sameBuildDB(t, locations.DBPath, before)
	if err := os.Symlink(filepath.Join(targets, "missing-again"), filepath.Join(vault, "Extra.md")); err != nil {
		t.Fatal(err)
	}
	requireBuildSkips(t, build(false), "Broken.md", "Extra.md", "broken.png", "closed/")
	sameBuildDB(t, locations.DBPath, before)
	buildTestWrite(t, targets, "Missing.md", "the symlink target is back")
	buildTestWrite(t, vault, "Sibling.md", "new sibling")
	requireBuildSkips(t, build(false), "Extra.md", "broken.png", "closed/")
	if notes := queryNodes(t, locations.DBPath, linkmodel.NodeTypeNote); len(notes) != 3 {
		t.Fatalf("not indexed after restoring the symlink target and adding a sibling: %v", notes)
	}
	if err := os.Remove(filepath.Join(targets, "Missing.md")); err != nil {
		t.Fatal(err)
	}
	requireBuildSkips(t, build(false), "Broken.md", "Extra.md", "broken.png", "closed/")
	if notes := queryNodes(t, locations.DBPath, linkmodel.NodeTypeNote); len(notes) != 2 {
		t.Fatalf("indexed the formerly readable broken symlink: %v", notes)
	}
	if err := os.Chmod(filepath.Join(vault, "closed"), 0o755); err != nil {
		t.Fatal(err)
	}
	requireBuildSkips(t, build(false), "Broken.md", "Extra.md", "broken.png")
	if notes := queryNodes(t, locations.DBPath, linkmodel.NodeTypeNote); len(notes) != 3 {
		t.Fatalf("notes after restoring directory access: %v", notes)
	}
}

func TestBuildUnreadableNotes(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkNearest, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			testBuildUnreadableNotes(t, mode)
		})
	}
}

func testBuildUnreadableNotes(t *testing.T, mode linkmodel.WikilinkMode) {
	vault, index := t.TempDir(), t.TempDir()
	locations := Locations{DBPath: filepath.Join(index, string(mode)+".sqlite")}
	fullLocation := Locations{DBPath: filepath.Join(index, "full.sqlite")}
	strict := Locations{DBPath: filepath.Join(index, "strict.sqlite")}
	write := func(path, content string) {
		buildTestWrite(t, vault, path, content)
	}
	if mode == linkmodel.WikilinkOff {
		write("mdhop.toml", "[meta]\nlink_keys = ['links']\n")
		write("Source.md", "---\nlinks: [Target, Missing]\n---\n")
	} else {
		write("Source.md", "[[Target]]\n[[Missing]]\n")
	}
	write("far/Target.md", "fallback")
	write("Missing.md", "first")
	assertDestinations := func(index string, want ...string) {
		t.Helper()
		var got []string
		for _, edge := range queryEdges(t, index, "Source.md") {
			got = append(got, edge.targetKey)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("links = %v, want %v", got, want)
		}
	}
	build := func(full bool, locations Locations) *BuildResult {
		t.Helper()
		result, err := BuildWithMode(vault, full, &mode, nil, locations)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	requireBuildSkips(t, build(false, locations))
	assertDestinations(locations.DBPath, vaultpath.Normalize("far/Target.md").NoteKey().String(), vaultpath.Normalize("Missing.md").NoteKey().String())
	before, err := os.Stat(locations.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	denyBuildTestPath(t, filepath.Join(vault, "Missing.md"), false)
	requireBuildSkips(t, build(false, locations))
	sameBuildDB(t, locations.DBPath, before)
	assertDestinations(locations.DBPath, vaultpath.Normalize("far/Target.md").NoteKey().String(), vaultpath.Normalize("Missing.md").NoteKey().String())
	requireBuildSkips(t, build(true, fullLocation), "Missing.md")
	assertDestinations(fullLocation.DBPath, vaultpath.Normalize("far/Target.md").NoteKey().String(), vaultpath.PhantomName("Missing").String())

	if err := os.Chmod(filepath.Join(vault, "Missing.md"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := buildStrict(vault, strict); err != nil {
		t.Fatal(err)
	}
	strictBefore, err := os.Stat(strict.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	write("Missing.md", "changed size")
	write("Target.md", "preferred")
	for _, path := range []string{"Missing.md", "Target.md"} {
		denyBuildTestPath(t, filepath.Join(vault, path), false)
	}
	auto := build(false, locations)
	full := build(true, fullLocation)
	requireBuildSkips(t, auto, "Missing.md", "Target.md")
	requireBuildSkips(t, full, "Missing.md", "Target.md")
	assertBuildMatchesFullResults(t, auto, full, locations.DBPath, fullLocation.DBPath)
	assertDestinations(locations.DBPath, vaultpath.Normalize("far/Target.md").NoteKey().String(), vaultpath.PhantomName("Missing").String())
	if _, err := Build(vault, strict); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("strict unreadable note: %v", err)
	}
	sameBuildDB(t, strict.DBPath, strictBefore)
	if _, err := runMutationAdd(t, vault, AddOptions{Files: []string{"Target.md"}}, locations); err == nil {
		t.Fatal("explicit add accepted an unreadable note")
	}
	if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{"Missing.md"}}, locations); err == nil {
		t.Fatal("explicit update accepted an unreadable note")
	}
	before, err = os.Stat(locations.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(vault, "Target.md"), 0o600); err != nil {
		t.Fatal(err)
	}
	write("Target.md", "updated while skipped")
	denyBuildTestPath(t, filepath.Join(vault, "Target.md"), false)
	requireBuildSkips(t, build(false, locations), "Missing.md", "Target.md")
	sameBuildDB(t, locations.DBPath, before)
	for _, path := range []string{"Missing.md", "Target.md"} {
		if err := os.Chmod(filepath.Join(vault, path), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	requireBuildSkips(t, build(false, locations))
	assertDestinations(locations.DBPath, vaultpath.Normalize("Target.md").NoteKey().String(), vaultpath.Normalize("Missing.md").NoteKey().String())
}

func TestBuildNearestUnreadableInputChangesPreserveIndex(t *testing.T) {
	vault := t.TempDir()
	nearest := linkmodel.WikilinkNearest
	locations := Locations{DBPath: filepath.Join(t.TempDir(), "nearest.sqlite")}
	buildTestWrite(t, vault, "Keep.md", "keep")
	if _, err := BuildWithMode(vault, false, &nearest, nil, locations); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(locations.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	buildTestWrite(t, vault, "Denied.md", "denied")
	full := filepath.Join(vault, "Denied.md")
	denyBuildTestPath(t, full, false)
	inputs, err := collectBuildInputs(disk.FromOS(vault), testIndexFiles(t, locations.DBPath, false), "", buildWikilinkMode{explicit: &nearest}, locations)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareBuild(inputs)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(full, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := buildPrepared(indexfs.FromLocation(disk.FromOS(locations.DBPath)), prepared, locations); err == nil || !strings.Contains(err.Error(), "changed during build") {
		t.Fatalf("accepted a formerly unreadable note during build: %v", err)
	}
	sameBuildDB(t, locations.DBPath, before)
}

func TestStatusOmitsUnreadableDirectory(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkOff} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			locations := Locations{DBPath: filepath.Join(t.TempDir(), "index.sqlite")}
			buildTestWrite(t, vault, "closed/A.md", "a")
			buildTestWrite(t, vault, "closed/a.png", "a")
			buildTestWrite(t, vault, "open/Modified.md", "before")
			buildTestWrite(t, vault, "open/Deleted.md", "deleted")
			if _, err := BuildWithMode(vault, false, &mode, nil, locations); err != nil {
				t.Fatal(err)
			}
			buildTestWrite(t, vault, "closed/New.md", "a")
			denyBuildTestPath(t, filepath.Join(vault, "closed"), true)
			buildTestWrite(t, vault, "open/Modified.md", "after editing")
			buildTestWrite(t, vault, "open/Added.md", "added")
			if err := os.Remove(filepath.Join(vault, "open/Deleted.md")); err != nil {
				t.Fatal(err)
			}
			result, err := Status(vault, locations)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(result.Untracked, []string{"open/Added.md"}) ||
				!slices.Equal(result.Modified, []string{"open/Modified.md"}) ||
				!slices.Equal(result.Deleted, []string{"open/Deleted.md"}) {
				t.Fatalf("status = %+v", result)
			}
		})
	}
}

func TestBuildNearestUnsearchableDirectory(t *testing.T) {
	vault, index := t.TempDir(), t.TempDir()
	nearest := linkmodel.WikilinkNearest
	locations := Locations{DBPath: filepath.Join(index, "nearest.sqlite")}
	strict := Locations{DBPath: filepath.Join(index, "strict.sqlite")}
	initial := Locations{DBPath: filepath.Join(index, "initial.sqlite")}
	build := func(full bool, location Locations) *BuildResult {
		t.Helper()
		result, err := BuildWithMode(vault, full, &nearest, nil, location)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	buildTestWrite(t, vault, "Keep.md", "before")
	buildTestWrite(t, vault, "closed/Child.md", "before")
	buildTestWrite(t, vault, "closed/nested/Child.md", "nested")
	requireBuildSkips(t, build(false, locations))
	if _, err := buildStrict(vault, strict); err != nil {
		t.Fatal(err)
	}
	strictBefore, err := os.Stat(strict.DBPath)
	if err != nil {
		t.Fatal(err)
	}

	closed := filepath.Join(vault, "closed")
	if err := os.Chmod(closed, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(closed, 0o755); err != nil {
			t.Error(err)
		}
	})
	entries, err := os.ReadDir(closed)
	if err != nil || len(entries) != 2 {
		t.Fatalf("list of protected directory entries: %v, %v", entries, err)
	}
	for _, path := range []string{"Child.md", "nested"} {
		_, err := os.Lstat(filepath.Join(closed, path))
		if err == nil && os.Geteuid() == 0 {
			t.Skip("test user can search chmod 0400 directories")
		}
		if !errors.Is(err, os.ErrPermission) {
			t.Fatalf("expected OS to deny lookup of %s: %v", path, err)
		}
	}
	t.Log("OS listed directory entries and denied both child lookups")
	buildTestWrite(t, vault, "Keep.md", "updated sibling")
	status, err := Status(vault, locations)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(status.Modified, []string{"Keep.md"}) || len(status.Untracked) != 0 || len(status.Deleted) != 0 {
		t.Fatalf("status = %+v", status)
	}
	for _, tc := range []struct {
		location Locations
		full     bool
	}{{locations, false}, {locations, true}, {initial, false}} {
		requireBuildSkips(t, build(tc.full, tc.location), "closed/")
		notes := queryNodes(t, tc.location.DBPath, linkmodel.NodeTypeNote)
		if len(notes) != 1 || notes[0].path != "Keep.md" {
			t.Fatalf("notes after skipping unsearchable directory: %v", notes)
		}
	}
	if _, err := BuildFull(vault, strict); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("strict build with unsearchable directory: %v", err)
	}
	sameBuildDB(t, strict.DBPath, strictBefore)
	if err := os.Chmod(closed, 0o755); err != nil {
		t.Fatal(err)
	}
	requireBuildSkips(t, build(false, locations))
	if notes := queryNodes(t, locations.DBPath, linkmodel.NodeTypeNote); len(notes) != 3 {
		t.Fatalf("notes after restoring search permission: %v", notes)
	}
}
