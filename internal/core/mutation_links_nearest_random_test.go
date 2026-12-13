package core

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestRandomMutationLinksNearest(t *testing.T) {
	seeds := regularMutationSeeds
	if value := os.Getenv("MDHOP_MUTATION_SEEDS"); value != "" {
		var err error
		seeds, err = strconv.Atoi(value)
		if err != nil || seeds < 1 {
			t.Fatalf("MDHOP_MUTATION_SEEDS must be a positive integer, got %q", value)
		}
	}
	for seed := range seeds {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			checkNearestMutationSequence(t, uint64(seed))
		})
	}
}

func checkNearestMutationSequence(t *testing.T, seed uint64) {
	random := rand.New(rand.NewPCG(seed, 0))
	dir := t.TempDir()
	vault := filepath.Join(dir, "vault")
	actual := Locations{DBPath: filepath.Join(dir, "mutation.sqlite")}
	oracle := Locations{DBPath: filepath.Join(dir, "full.sqlite")}
	mode := linkmodel.WikilinkNearest
	buildTestWrite(t, vault, "mdhop.toml", "[meta]\nlink_keys = ['raw']\n[meta.types]\nrank = 'number'\n")

	dirs := []string{"alpha", "B", "gamma", "Zebra", "Zulu", "archive"}
	random.Shuffle(len(dirs), func(i, j int) { dirs[i], dirs[j] = dirs[j], dirs[i] })
	left, right, moved, stored, published, holding := dirs[0], dirs[1], dirs[2], dirs[3], dirs[4], dirs[5]
	name := []string{"Note", "Note with spaces", "Note%"}[random.IntN(3)]
	base := name + ".md"
	pending := path.Join(holding, "Missing.md")
	target := path.Join(right, "deep", base)
	sources := []string{path.Join(left, "Source.md"), path.Join(right, "Observer.md"), "Root.md"}
	noteLines := make([][]string, len(sources))
	pinned := make([]bool, len(sources))
	candidates := []string{base, target, path.Join(right, "deep", stored, base), path.Join(right, "later", base)}
	for _, candidate := range candidates {
		buildTestWrite(t, vault, candidate, "# Heading\n")
	}
	for i, source := range sources {
		relative, err := filepath.Rel(path.Dir(source), target)
		if err != nil {
			t.Fatal(err)
		}
		wikiPath := strings.TrimSuffix(target, ".md")
		if random.IntN(2) == 0 {
			wikiPath = strings.TrimSuffix(filepath.ToSlash(relative), ".md")
			if !strings.HasPrefix(wikiPath, "../") {
				wikiPath = "./" + wikiPath
			}
		}
		markdownPath := "/" + target
		if random.IntN(2) == 0 {
			markdownPath = filepath.ToSlash(relative)
		}
		lines := []string{
			"---",
			"rank: 1",
			fmt.Sprintf("quoted: \"[[%s#Heading|quoted]]\"", name),
			fmt.Sprintf("raw: %q", name),
			"---",
			"# Heading",
			fmt.Sprintf("[[%s#Heading|plain]]", name),
			fmt.Sprintf("![[%s#Heading|embed]]", name),
			fmt.Sprintf("[[%s#Heading|wiki]]", wikiPath),
			fmt.Sprintf("[explicit](%s#Heading)", mutationMarkdownPath(markdownPath)),
			"[[Missing#Heading|pending]]",
		}
		noteLines[i] = lines
		buildTestWrite(t, vault, source, strings.Join(lines, "\n")+"\n")
		t.Logf("initial %s: %q", source, lines)
	}
	t.Logf("initial candidates: %v; path target: %s", candidates, target)
	if _, err := BuildWithMode(vault, true, &mode, nil, actual); err != nil {
		t.Fatalf("initial build: %v", err)
	}

	promoted := false
	check := func(operation string) {
		t.Helper()
		t.Logf("%s: sources=%v candidates=%v path target=%s", operation, sources, candidates, target)
		if _, err := BuildWithMode(vault, true, &mode, nil, oracle); err != nil {
			t.Fatalf("full build after %s: %v", operation, err)
		}
		got, want := buildSemantics(t, actual.DBPath), buildSemantics(t, oracle.DBPath)
		if !slices.Equal(got, want) {
			t.Fatalf("index differs from full build after %s\nmutation only: %s\nfull only: %s",
				operation, strings.Join(mutationIndexDifference(got, want), "\n"), strings.Join(mutationIndexDifference(want, got), "\n"))
		}
		links := readMutationLinks(t, actual.DBPath)
		for i, source := range sources {
			content, err := os.ReadFile(filepath.Join(vault, source))
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(string(content), "\n")
			if len(lines) != len(noteLines[i])+1 || lines[1] != noteLines[i][1] {
				t.Fatalf("after %s: %s has unexpected lines %q", operation, source, lines)
			}
			nearest := nearestMutationCandidate(source, candidates)
			for _, expected := range []struct {
				line int
				kind linkmodel.LinkType
			}{
				{3, linkmodel.FrontmatterWikilink},
				{4, linkmodel.FrontmatterPath},
				{7, linkmodel.Wikilink},
				{8, linkmodel.Wikilink},
				{9, linkmodel.Wikilink},
				{10, linkmodel.Markdown},
				{11, linkmodel.Wikilink},
			} {
				line := expected.line
				slot := mutationLinkSlot{source: source, line: line}
				link, ok := links[slot]
				if !ok || link.kind.String() != expected.kind.String() {
					t.Fatalf("after %s: %s:%d got %+v (present=%t), want %s", operation, source, line, link, ok, expected.kind)
				}
				delete(links, slot)
				destination := nearest
				switch line {
				case 9, 10:
					destination = target
				case 11:
					if lines[line-1] != noteLines[i][line-1] {
						t.Fatalf("after %s: pending bare link changed at %s:%d: %q", operation, source, line, lines[line-1])
					}
					destination = ""
					if promoted {
						destination = pending
					}
				case 3, 7, 8:
					if pinned[i] {
						destination = base
						_, wiki, found := strings.Cut(lines[line-1], "[[")
						wikiPath, fragment, hasFragment := strings.Cut(wiki, "#Heading")
						_, original, _ := strings.Cut(noteLines[i][line-1], "#Heading")
						if !found || !hasFragment || !strings.Contains(wikiPath, "/") || fragment != original {
							t.Fatalf("after %s: %s:%d did not explicitly pin root: %q", operation, source, line, lines[line-1])
						}
						break
					}
					fallthrough
				case 4:
					if lines[line-1] != noteLines[i][line-1] {
						t.Fatalf("after %s: bare link changed at %s:%d: got %q, want %q",
							operation, source, line, lines[line-1], noteLines[i][line-1])
					}
				}
				if (destination == "" && link.targetType != linkmodel.NodeTypePhantom) ||
					(destination != "" && (link.targetType != linkmodel.NodeTypeNote || link.target != destination)) {
					t.Fatalf("after %s: %s:%d got %+v, want note %q (empty means phantom)",
						operation, source, line, link, destination)
				}
				if line != 4 && link.subpath != "#Heading" {
					t.Fatalf("after %s: %s:%d lost subpath: %+v", operation, source, line, link)
				}
			}
			for _, label := range []struct {
				line   int
				suffix string
			}{{9, "|wiki]]"}, {10, "[explicit]("}} {
				if !strings.Contains(lines[label.line-1], label.suffix) {
					t.Fatalf("after %s: %s:%d lost display text: %q", operation, source, label.line, lines[label.line-1])
				}
			}
		}
		if len(links) != 0 {
			t.Fatalf("after %s: unexpected links %v", operation, links)
		}
	}
	mustSucceed := func(operation string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", operation, err)
		}
	}
	check("initial build")

	nearLeft := path.Join(left, base)
	buildTestWrite(t, vault, nearLeft, "# Heading\n")
	buildTestWrite(t, vault, pending, "# Heading\n")
	_, err := runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*AddResult, error) {
		return Add(vault, AddOptions{Files: []string{nearLeft, pending}, AutoDisambiguate: true}, actual)
	})
	mustSucceed("add", err)
	candidates = append(candidates, nearLeft)
	promoted = true
	check("add nearby candidate and promote phantom")

	steps := []func(){
		func() {
			dst := path.Join(right, published, "Renamed "+name+".md")
			_, err := runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*MoveResult, error) { return Move(vault, MoveOptions{From: target, To: dst}, actual) })
			mustSucceed("move explicit target", err)
			candidates = slices.DeleteFunc(candidates, func(candidate string) bool { return candidate == target })
			target = dst
			check("move and rename a candidate with explicit incoming links")
		},
		func() {
			content, err := os.ReadFile(filepath.Join(vault, sources[1]))
			mustSucceed("read source for update", err)
			noteLines[1][1] = "rank: 20"
			buildTestWrite(t, vault, sources[1], strings.Replace(string(content), "rank: 1", noteLines[1][1], 1))
			_, err = runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*UpdateResult, error) {
				return Update(vault, UpdateOptions{Files: []string{sources[1]}}, actual)
			})
			mustSucceed("update metadata", err)
			check("update metadata and reindex links")
		},
		func() {
			_, err := runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*SetResult, error) {
				return Set(vault, SetOptions{File: sources[0], Key: "rank", Value: SetScalar("30")}, actual)
			})
			mustSucceed("set metadata", err)
			noteLines[0][1] = `rank: "30"`
			check("set metadata and reindex links")
		},
	}
	random.Shuffle(len(steps), func(i, j int) { steps[i], steps[j] = steps[j], steps[i] })
	for _, step := range steps {
		step()
	}

	dst := path.Join(right, path.Base(sources[0]))
	_, err = runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*MoveResult, error) { return Move(vault, MoveOptions{From: sources[0], To: dst}, actual) })
	mustSucceed("move source", err)
	sources[0] = dst
	check("move source across candidates")

	_, err = runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*MoveDirResult, error) {
		return MoveDir(vault, MoveDirOptions{FromDir: right, ToDir: moved}, actual)
	})
	mustSucceed("move directory", err)
	dirMove := vaultMutation{command: "move-dir", from: right, to: moved}
	for i, source := range sources {
		sources[i] = dirMove.movedPath(source)
	}
	for i, candidate := range candidates {
		candidates[i] = dirMove.movedPath(candidate)
	}
	target = dirMove.movedPath(target)
	check("move directory with sources and candidates")

	_, err = runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*MoveDirResult, error) {
		return MoveTemplate(vault, MoveTemplateOptions{From: sources[0], Template: left + "/{basename}"}, actual)
	})
	mustSucceed("move template", err)
	sources[0] = path.Join(left, path.Base(sources[0]))
	check("move source by template")

	remove := func(file string, update bool) {
		t.Helper()
		operation := "delete --rm"
		if update {
			mustSucceed("remove file before update", os.Remove(filepath.Join(vault, file)))
			_, err := runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*UpdateResult, error) { return Update(vault, UpdateOptions{Files: []string{file}}, actual) })
			mustSucceed("update missing candidate", err)
			operation = "update missing file"
		} else {
			_, err := runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*DeleteResult, error) {
				return Delete(vault, DeleteOptions{Files: []string{file}, RemoveFiles: true}, actual)
			})
			mustSucceed("delete candidate", err)
		}
		candidates = slices.DeleteFunc(candidates, func(candidate string) bool { return candidate == file })
		check(operation + " " + file)
	}
	remove(nearLeft, seed%2 == 0)
	remove(path.Join(moved, "deep", stored, base), seed%2 != 0)
	remove(path.Join(moved, "later", base), seed%2 == 0)
	remove(base, seed%2 != 0)

	buildTestWrite(t, vault, base, "# Heading\n")
	buildTestWrite(t, vault, nearLeft, "# Heading\n")
	_, err = runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*AddResult, error) {
		return Add(vault, AddOptions{Files: []string{base, nearLeft}, AutoDisambiguate: true}, actual)
	})
	mustSucceed("restore candidates", err)
	candidates = append(candidates, base, nearLeft)
	check("restore candidates")

	_, err = runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*DisambiguateResult, error) {
		return Disambiguate(vault, DisambiguateOptions{Name: name, Target: base}, actual)
	})
	mustSucceed("disambiguate matching target", err)
	pinned[1], pinned[2] = true, true
	check("disambiguate only sources already pointing to root")

	_, err = runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*DisambiguateResult, error) {
		return Disambiguate(vault, DisambiguateOptions{Name: name, Target: base, Files: []string{sources[0]}}, actual)
	})
	mustSucceed("disambiguate scoped source", err)
	pinned[0] = true
	check("disambiguate selected source despite closer candidate")
}

func nearestMutationCandidate(source string, candidates []string) string {
	for dir := path.Dir(source); ; dir = path.Dir(dir) {
		if candidate := searchMutationCandidateDir(dir, candidates); candidate != "" {
			return candidate
		}
		if dir == "." {
			return ""
		}
	}
}

func searchMutationCandidateDir(dir string, candidates []string) string {
	prefix := dir + "/"
	if dir == "." {
		prefix = ""
	}
	var children []string
	for _, candidate := range candidates {
		if path.Dir(candidate) == dir {
			return candidate
		}
		if local, ok := strings.CutPrefix(candidate, prefix); ok {
			child, _, _ := strings.Cut(local, "/")
			if !slices.Contains(children, child) {
				children = append(children, child)
			}
		}
	}
	slices.SortFunc(children, func(a, b string) int {
		return strings.Compare(strings.ToLower(a), strings.ToLower(b))
	})
	for _, child := range children {
		if candidate := searchMutationCandidateDir(path.Join(dir, child), candidates); candidate != "" {
			return candidate
		}
	}
	return ""
}
