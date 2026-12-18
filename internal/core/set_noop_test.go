package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
)

func TestSetUnchangedPreservesNoteAndBuildState(t *testing.T) {
	vault, indexes := t.TempDir(), t.TempDir()
	location := Locations{DBPath: filepath.Join(indexes, "index.sqlite")}
	note := filepath.Join(vault, "Note.md")
	const content = "---\nstatus: active\nitems:\n  - \"one\"\n  - \"two\"\n---\n"
	buildTestWrite(t, vault, "Note.md", content)
	buildTestWrite(t, vault, "Source.md", "[[Old]]\n")
	buildTestWrite(t, vault, "Old.md", "")
	buildTestWrite(t, vault, "New.md", "")
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(note)
	if err != nil {
		t.Fatal(err)
	}
	index := mustReadFile(t, location.DBPath)
	for _, opts := range []SetOptions{
		{File: "Note.md", Key: "status", Value: SetScalar("active")},
		{File: "Note.md", Key: "items", Value: SetSequence([]string{"one", "two"})},
	} {
		result, err := runMutationSet(t, vault, opts, location)
		if err != nil {
			t.Fatal(err)
		}
		want := &SetResult{File: opts.File, Key: opts.Key, Value: opts.Value}
		if !reflect.DeepEqual(result, want) {
			t.Fatalf("set = %+v, want %+v", result, want)
		}
		after, err := os.Stat(note)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(before, after) || before.ModTime().UnixNano() != after.ModTime().UnixNano() {
			t.Fatalf("%s: same file = %v, mtime ns = %d, want %d", opts.Key, os.SameFile(before, after), after.ModTime().UnixNano(), before.ModTime().UnixNano())
		}
		if got := readVaultFile(t, vault, "Note.md"); got != content {
			t.Fatalf("note = %q, want %q", got, content)
		}
		if !bytes.Equal(index, mustReadFile(t, location.DBPath)) {
			t.Fatal("set changed the index")
		}
		assertNoSetTempFiles(t, vault)
		record, err := readMutationRecord(disk.FromOS(location.DBPath))
		if err != nil || record != nil {
			t.Fatalf("interruption record = %+v, %v", record, err)
		}
	}

	source := filepath.Join(vault, "Source.md")
	sourceInfo, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	buildTestWrite(t, vault, "Source.md", "[[New]]\n")
	if err := os.Chtimes(source, sourceInfo.ModTime(), sourceInfo.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	if got, err := ResolveAtLine(vault, "Source.md", "[[Old]]", 1, location); err != nil || got.Path != "Old.md" {
		t.Fatalf("normal build did not reuse the indexed link: %+v, %v", got, err)
	}
	if _, err := BuildWithMode(vault, true, nil, nil, location); err != nil {
		t.Fatal(err)
	}
	if got, err := ResolveAtLine(vault, "Source.md", "[[New]]", 1, location); err != nil || got.Path != "New.md" {
		t.Fatalf("full build did not read the changed link: %+v, %v", got, err)
	}
}

func TestNearestSetUnchangedDiagnosesCurrentMetadataAndAliases(t *testing.T) {
	vault, indexes := t.TempDir(), t.TempDir()
	location := Locations{
		DBPath:     filepath.Join(indexes, "index.sqlite"),
		ConfigPath: filepath.Join(indexes, "config.toml"),
	}
	buildTestWrite(t, indexes, "config.toml", "")
	buildTestWrite(t, vault, "Note.md", "---\nstatus: active\ndue: invalid\n---\n")
	for _, alias := range []string{"B.md", "A.md", "asset.txt"} {
		if err := os.Symlink("Note.md", filepath.Join(vault, alias)); err != nil {
			t.Fatal(err)
		}
	}
	mode := linkmodel.WikilinkNearest
	if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
		t.Fatal(err)
	}

	buildTestWrite(t, indexes, "config.toml", "[meta.types]\ndue = 'date'\n")
	opts := SetOptions{File: "Note.md", Key: "status", Value: SetScalar("active")}
	index := mustReadFile(t, location.DBPath)
	result, err := runMutationSet(t, vault, opts, location)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Warnings) != 3 {
		t.Fatalf("warnings = %+v, want selected note and two aliases", result.Warnings)
	}
	for i, path := range []string{"Note.md", "A.md", "B.md"} {
		warning := result.Warnings[i]
		if warning.Path != path || !strings.HasPrefix(warning.Text, path+":3: ") || !strings.HasSuffix(warning.Text, " (key=due)") {
			t.Errorf("warning %d = %+v, want %s:3 with key due", i, warning, path)
		}
	}

	buildTestWrite(t, indexes, "config.toml", "[broken")
	if _, err := runMutationSet(t, vault, opts, location); err == nil {
		t.Fatal("set accepted invalid configuration")
	}
	if !bytes.Equal(index, mustReadFile(t, location.DBPath)) {
		t.Fatal("set changed the index")
	}
}

func TestSetUnchangedRejectsStaleSource(t *testing.T) {
	vault, indexes := t.TempDir(), t.TempDir()
	location := Locations{DBPath: filepath.Join(indexes, "index.sqlite")}
	buildTestWrite(t, vault, "Note.md", "---\nstatus: active\n---\n")
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(vault, "Note.md")
	info, err := os.Stat(note)
	if err != nil {
		t.Fatal(err)
	}
	mtime := info.ModTime().Add(time.Second)
	if err := os.Chtimes(note, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	index := mustReadFile(t, location.DBPath)
	opts := SetOptions{File: "Note.md", Key: "status", Value: SetScalar("active")}
	if _, err := runMutationSet(t, vault, opts, location); !errors.Is(err, ErrSourceStale) {
		t.Fatalf("set error = %v, want %v", err, ErrSourceStale)
	}
	if !bytes.Equal(index, mustReadFile(t, location.DBPath)) {
		t.Fatal("stale set changed the index")
	}
}

func TestSetUnchangedRejectsAmbiguousLinkUnderCurrentConfig(t *testing.T) {
	vault, indexes := t.TempDir(), t.TempDir()
	location := Locations{DBPath: filepath.Join(indexes, "index.sqlite"), ConfigPath: filepath.Join(indexes, "config.toml")}
	buildTestWrite(t, indexes, "config.toml", "")
	buildTestWrite(t, vault, "Note.md", "---\nstatus: active\nrelated: Other.md\n---\n")
	buildTestWrite(t, vault, "one/Other.md", "")
	buildTestWrite(t, vault, "two/Other.md", "")
	mode := linkmodel.WikilinkStrict
	if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
		t.Fatal(err)
	}
	index := mustReadFile(t, location.DBPath)
	buildTestWrite(t, indexes, "config.toml", "[meta]\nlink_keys = ['related']\n")
	opts := SetOptions{File: "Note.md", Key: "status", Value: SetScalar("active")}
	if _, err := runMutationSet(t, vault, opts, location); !errors.Is(err, ErrAmbiguousLink) {
		t.Fatalf("set error = %v, want %v", err, ErrAmbiguousLink)
	}
	if !bytes.Equal(index, mustReadFile(t, location.DBPath)) {
		t.Fatal("set with an ambiguous link changed the index")
	}
}

func TestSetUnchangedRejectsChangesDuringDiagnosis(t *testing.T) {
	for _, scenario := range []string{"source-signature", "alias-retarget"} {
		t.Run(scenario, func(t *testing.T) {
			vault, indexes := t.TempDir(), t.TempDir()
			location := Locations{DBPath: filepath.Join(indexes, "index.sqlite")}
			const content = "---\nstatus: active\n---\n"
			buildTestWrite(t, vault, "Note.md", content)
			buildTestWrite(t, vault, "Other.md", content)
			alias := filepath.Join(vault, "Alias.md")
			if err := os.Symlink("Note.md", alias); err != nil {
				t.Fatal(err)
			}
			mode := linkmodel.WikilinkNearest
			if _, err := BuildWithMode(vault, true, &mode, nil, location); err != nil {
				t.Fatal(err)
			}
			index := mustReadFile(t, location.DBPath)
			beforeRewriteRead(t, func(path string) error {
				if scenario == "alias-retarget" {
					retargetSetTestLink(t, alias, "Other.md")
					return nil
				}
				info, err := os.Stat(path)
				if err != nil {
					return err
				}
				mtime := info.ModTime().Add(time.Second)
				return os.Chtimes(path, mtime, mtime)
			})
			opts := SetOptions{File: "Note.md", Key: "status", Value: SetScalar("active")}
			var conflict *mutation.ForwardRewriteConflict
			if _, err := runMutationSet(t, vault, opts, location); !errors.As(err, &conflict) {
				t.Fatalf("set error = %v, want a rewrite conflict", err)
			}
			if got := readVaultFile(t, vault, "Note.md"); got != content {
				t.Fatalf("note = %q, want %q", got, content)
			}
			if !bytes.Equal(index, mustReadFile(t, location.DBPath)) {
				t.Fatal("conflicting set changed the index")
			}
			assertPathAbsent(t, location.DBPath+mutationRecordSuffix)
		})
	}
}

func TestSetStoresDifferentBytesAndLeavesInvalidatedBuildStateAlone(t *testing.T) {
	vault, indexes := t.TempDir(), t.TempDir()
	location := Locations{DBPath: filepath.Join(indexes, "index.sqlite")}
	buildTestWrite(t, vault, "Note.md", "---\nstatus: 'active'\n---\n")
	if _, err := Build(vault, location); err != nil {
		t.Fatal(err)
	}

	note := filepath.Join(vault, "Note.md")
	for _, step := range []struct {
		key, value, content string
		created             bool
	}{
		{"status", "active", "---\nstatus: active\n---\n", false},
		{"status", "inactive", "---\nstatus: inactive\n---\n", false},
		{"owner", "Alice", "---\nstatus: inactive\nowner: Alice\n---\n", true},
	} {
		before, err := os.Stat(note)
		if err != nil {
			t.Fatal(err)
		}
		opts := SetOptions{File: "Note.md", Key: step.key, Value: SetScalar(step.value)}
		result, err := runMutationSet(t, vault, opts, location)
		if err != nil || result.Created != step.created {
			t.Fatalf("set = %+v, %v, want created=%t", result, err, step.created)
		}
		after, err := os.Stat(note)
		if err != nil {
			t.Fatal(err)
		}
		if os.SameFile(before, after) || readVaultFile(t, vault, "Note.md") != step.content {
			t.Fatalf("set did not replace the note with %q", step.content)
		}
		meta, err := Inspect(vault, "Note.md", InspectOptions{Fields: []string{"meta"}}, location)
		if err != nil || !slices.Equal(meta.Meta.Value()[step.key], []string{step.value}) {
			t.Fatalf("indexed metadata = %+v, error %v, want %s=%q", meta, err, step.key, step.value)
		}
	}

	index := mustReadFile(t, location.DBPath)
	opts := SetOptions{File: "Note.md", Key: "owner", Value: SetScalar("Alice")}
	if _, err := runMutationSet(t, vault, opts, location); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(index, mustReadFile(t, location.DBPath)) {
		t.Fatal("unchanged set altered the invalidated index")
	}
}
