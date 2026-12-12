package core

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

const incrementalBuildSeedCount = 32

// Keep at most one spelling per directory so the same sequences also run on
// case-insensitive filesystems. Target.png.md competes with the asset for [[Target.png]].
var incrementalBuildPaths = []string{
	"Target.md", "one/Target.md", "two/target.md",
	"Target.png.md", "Target.png", "one/Target.png", "two/target.png",
	"one/deep/Other.md", "two/Other.md",
}

func TestRandomIncrementalBuild(t *testing.T) {
	testRandomIncrementalBuild(t, linkmodel.WikilinkStrict, []string{"recovery", "root priority"})
}

func TestRandomIncrementalBuildNearest(t *testing.T) {
	testRandomIncrementalBuild(t, linkmodel.WikilinkNearest, []string{"source-dependent basename"})
}

func testRandomIncrementalBuild(t *testing.T, mode linkmodel.WikilinkMode, modeReaches []string) {
	seeds := incrementalBuildSeedCount
	if value := os.Getenv("MDHOP_INCREMENTAL_BUILD_SEEDS"); value != "" {
		var err error
		seeds, err = strconv.Atoi(value)
		if err != nil || seeds < 1 {
			t.Fatalf("MDHOP_INCREMENTAL_BUILD_SEEDS must be a positive integer: %q", value)
		}
	}
	reached := make(map[string]bool)
	ran := 0
	for seed := range seeds {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			ran++
			runIncrementalBuildSequence(t, uint64(seed), mode, reached)
		})
	}
	if ran == seeds && seeds >= incrementalBuildSeedCount {
		for _, name := range append([]string{"edit", "add", "delete", "rename", "warning", "case-folded candidate", "note and asset"}, modeReaches...) {
			if !reached[name] {
				t.Errorf("generated sequences did not reach %s", name)
			}
		}
	}
}

func runIncrementalBuildSequence(t *testing.T, seed uint64, mode linkmodel.WikilinkMode, reached map[string]bool) {
	random := rand.New(rand.NewPCG(seed, 0))
	workspace := t.TempDir()
	vault := filepath.Join(workspace, "vault")
	fullLocation := Locations{DBPath: filepath.Join(workspace, "full.sqlite")}
	present := map[string]bool{"one/Target.md": true}
	stamp := time.Unix(1700000000, 0)
	write := func(path, content string) {
		t.Helper()
		buildTestWrite(t, vault, path, content)
		full := filepath.Join(vault, path)
		if err := os.Chtimes(full, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	writeNote := func(path string) {
		t.Helper()
		rank := []string{"bad", "123"}[random.IntN(2)]
		link := []string{"[[Target]]", "[[target.png]]", "[other](/one/deep/Other.md#Heading)"}[random.IntN(3)]
		content := fmt.Sprintf("---\nrank: %s\nrelated: '[[Target]]'\n---\n%s #tag%d\n", rank, link, random.IntN(3))
		if path == "Source.md" {
			content += "[[Target]] [[Target.png]] ![image](/one/Target.png) [ref][dest]\n\n[dest]: /two/target.md#Heading\n"
		}
		t.Logf("write %s = %q", path, content)
		write(path, content)
	}
	write("mdhop.toml", fmt.Sprintf("[build]\nwikilink_mode = %q\nexclude_paths = ['mdhop.toml']\n[meta]\nlink_keys = ['related']\n[meta.types]\nrank = 'number'\n", mode))
	writeNote("Source.md")
	writeNote("one/Target.md")
	if mode == linkmodel.WikilinkNearest {
		write("one/Source.md", "[[Target]]\n")
		write("two/Source.md", "[[Target]]\n")
	}
	assertBuildMatchesFull(t, vault)
	autoPath := dbPath(vault)
	wasAmbiguous := false
	for step := 1; step <= 16; step++ {
		stamp = stamp.Add(time.Second)
		var existing, absent []string
		for _, path := range incrementalBuildPaths {
			if present[path] {
				existing = append(existing, path)
			} else {
				absent = append(absent, path)
			}
		}
		editable := append(existing, "Source.md")
		operations := []string{"edit"}
		if len(absent) > 0 {
			operations = append(operations, "add")
		}
		if len(existing) > 0 {
			operations = append(operations, "delete")
			if len(absent) > 0 {
				operations = append(operations, "rename")
			}
		}
		operation := operations[random.IntN(len(operations))]
		t.Logf("step %d: %s", step, operation)
		switch operation {
		case "edit", "add":
			candidates := editable
			if operation == "add" {
				candidates = absent
			}
			path := candidates[random.IntN(len(candidates))]
			if strings.HasSuffix(path, ".md") {
				writeNote(path)
			} else {
				content := fmt.Sprintf("asset %d", step)
				t.Logf("write %s = %q", path, content)
				write(path, content)
			}
			if operation == "add" {
				present[path] = true
			}
		case "delete", "rename":
			path := existing[random.IntN(len(existing))]
			oldPath := filepath.Join(vault, path)
			if operation == "delete" {
				t.Logf("remove %s", path)
				if err := os.Remove(oldPath); err != nil {
					t.Fatal(err)
				}
			} else {
				target := absent[random.IntN(len(absent))]
				t.Logf("rename %s to %s", path, target)
				newPath := filepath.Join(vault, target)
				if err := os.MkdirAll(filepath.Dir(newPath), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(oldPath, newPath); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(newPath, stamp, stamp); err != nil {
					t.Fatal(err)
				}
				present[target] = true
			}
			delete(present, path)
		}

		auto, autoErr := Build(vault)
		full, fullErr := BuildFull(vault, fullLocation)
		if mode == linkmodel.WikilinkStrict && fullErr != nil && strings.HasPrefix(fullErr.Error(), "ambiguous link:") &&
			autoErr != nil && strings.HasPrefix(autoErr.Error(), "ambiguous link:") {
			wasAmbiguous = true
			continue
		}
		if autoErr != nil || fullErr != nil {
			t.Errorf("step %d build errors: auto=%v, full=%v", step, autoErr, fullErr)
			continue
		}
		if !assertBuildMatchesFullResults(t, auto, full, autoPath, fullLocation.DBPath) {
			t.Logf("mismatch at step %d", step)
			continue
		}
		reached[operation] = true
		if mode == linkmodel.WikilinkNearest && present["one/Target.md"] && present["two/target.md"] {
			one, oneErr := Resolve(vault, "one/Source.md", "[[Target]]")
			two, twoErr := Resolve(vault, "two/Source.md", "[[Target]]")
			if oneErr != nil || twoErr != nil || one.Path != "one/Target.md" || two.Path != "two/target.md" {
				t.Errorf("step %d: two scope-relative targets = %+v (%v), %+v (%v)", step, one, oneErr, two, twoErr)
			} else {
				reached["source-dependent basename"] = true
			}
		}
		if len(full.Warnings) > 0 {
			reached["warning"] = true
		}
		if wasAmbiguous {
			reached["recovery"] = true
			wasAmbiguous = false
		}
		if present["Target.md"] && (present["one/Target.md"] || present["two/target.md"]) {
			reached["root priority"] = true
		}
		if present["two/target.md"] && !present["Target.md"] && !present["one/Target.md"] {
			reached["case-folded candidate"] = true
		}
		if present["Target.png.md"] && slices.ContainsFunc(incrementalBuildAssetPaths, func(path string) bool { return present[path] }) {
			reached["note and asset"] = true
		}
	}
}

var incrementalBuildAssetPaths = []string{"Target.png", "one/Target.png", "two/target.png"}
