package core

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

type mutationLinkSlot struct {
	source  string
	line    int
	ordinal int
}

type mutationLink struct {
	target     string
	kind       linkmodel.LinkType
	targetType linkmodel.NodeType
	subpath    string
	raw        string
}

type vaultMutation struct {
	command string
	from    string
	to      string
	scope   []string
	content string // for add, staged on disk immediately before the command
}

func (m vaultMutation) String() string {
	return fmt.Sprintf("%s from=%q to=%q scope=%q", m.command, m.from, m.to, m.scope)
}

func (m vaultMutation) movedPath(path string) string {
	if m.command == "move" && path == m.from {
		return m.to
	}
	if m.command == "move-dir" {
		if tail, ok := strings.CutPrefix(path, m.from+"/"); ok {
			return m.to + "/" + tail
		}
	}
	return path
}

const regularMutationSeeds = 32

var labelRegressionSeeds = []uint64{29, 305}

// requiredMutationReaches names rewrite paths observed in the full build.
// A sweep that misses one would pass without exercising that path.
var requiredMutationReaches = []string{
	"move: basename link to a moved note with a new basename",
	"move: basename link to a moved note with the same basename",
	"move: path link to a moved note",
	"move: outgoing link of the moved note",
	"move: basename link to a note that did not move",
	"move: phantom promotion",
	"move-dir: path link to a moved note",
	"move-dir: outgoing link of the moved note",
	"move-dir: phantom promotion",
	"add: basename link to a note that did not move",
	"add: phantom promotion",
	"disambiguate: basename link to a note that did not move",
	"disambiguate --file: basename link to a note that did not move",
	"move: incoming Markdown link with a wikilink label",
}

func TestRandomMutationLinks(t *testing.T) {
	reached := make(map[string]bool)
	var seeds []uint64
	if count := os.Getenv("MDHOP_MUTATION_SEEDS"); count != "" {
		n, err := strconv.Atoi(count)
		if err != nil || n < 1 {
			t.Fatalf("MDHOP_MUTATION_SEEDS must be a positive integer, got %q", count)
		}
		for seed := range n {
			seeds = append(seeds, uint64(seed))
		}
	} else {
		for seed := range regularMutationSeeds {
			seeds = append(seeds, uint64(seed))
		}
		for _, seed := range labelRegressionSeeds {
			if !slices.Contains(seeds, seed) {
				seeds = append(seeds, seed)
			}
		}
	}
	ran := 0
	for _, seed := range seeds {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			ran++
			checkMutationSequence(t, seed, reached)
		})
	}
	if ran != len(seeds) {
		return // A -run filter selected some seeds; totals do not apply.
	}
	observed := slices.Sorted(maps.Keys(reached))
	t.Logf("reached rewrite paths:\n%s", strings.Join(observed, "\n"))
	if len(seeds) < regularMutationSeeds {
		t.Logf("fewer seeds than the regular suite; required rewrite paths are not checked")
	} else {
		for _, reach := range requiredMutationReaches {
			if !reached[reach] {
				t.Errorf("no seed reached %q", reach)
			}
		}
	}
}

func checkMutationSequence(t *testing.T, seed uint64, reached map[string]bool) {
	random := rand.New(rand.NewPCG(seed, 0))
	vault := filepath.Join(t.TempDir(), "vault")
	actual := Locations{DBPath: filepath.Join(filepath.Dir(vault), "mutation.sqlite")}
	oracle := Locations{DBPath: filepath.Join(filepath.Dir(vault), "full.sqlite")}

	var pool []string
	for _, dir := range []string{"", "one", "two", "one/deep", "two/deep"} {
		for _, name := range []string{"A.md", "B note.md", "C%.md"} {
			pool = append(pool, filepath.Join(dir, name))
		}
	}
	initial := random.Perm(len(pool))[:3+random.IntN(4)]
	paths := make([]string, 0, len(pool))
	for _, i := range initial {
		paths = append(paths, pool[i])
	}
	for i, path := range paths {
		content := randomMutationNote(t, random, path, paths, pool)
		if i == 0 {
			target := paths[random.IntN(len(paths))]
			switch seed % 4 {
			case 0, 1, 3:
				outer := paths[random.IntN(len(paths))]
				wiki := mutationWikiBasename(target, paths)
				if wiki == "" {
					wiki = strings.TrimSuffix(target, ".md")
				}
				content += fmt.Sprintf("\n[see [[%s]]](%s)\n", wiki, mutationMarkdownPath("/"+outer))
				literalWiki := strings.ReplaceAll(wiki, " ", "%20")
				content += fmt.Sprintf("\n[destination](/0[[%s]]0.md) [[%s]]\n", literalWiki, wiki)
			case 2:
				content += fmt.Sprintf("\n[shown](%s#`Heading`)\n", mutationMarkdownPath("/"+target))
			}
		}
		buildTestWrite(t, vault, path, content)
		t.Logf("initial %s: %q", path, content)
	}
	if _, err := buildFullStrict(vault, actual); err != nil {
		t.Fatalf("initial full build: %v", err)
	}
	before := readMutationLinks(t, actual.DBPath)
	commands := []string{"move", "add", "disambiguate"}
	for round := range 3 {
		random.Shuffle(len(commands), func(i, j int) { commands[i], commands[j] = commands[j], commands[i] })
		for offset, command := range commands {
			m := planRandomMutation(t, random, command, pool, paths)
			t.Logf("step %d: %s", round*len(commands)+offset+1, m)
			var err error
			switch m.command {
			case "move":
				_, err = runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*MoveResult, error) { return Move(vault, MoveOptions{From: m.from, To: m.to}, actual) })
			case "move-dir":
				_, err = runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*MoveDirResult, error) {
					return MoveDir(vault, MoveDirOptions{FromDir: m.from, ToDir: m.to}, actual)
				})
			case "add":
				t.Logf("new %s: %q", m.to, m.content)
				buildTestWrite(t, vault, m.to, m.content)
				_, err = runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*AddResult, error) {
					return Add(vault, AddOptions{Files: []string{m.to}, AutoDisambiguate: true}, actual)
				})
			case "disambiguate":
				_, err = runMutationWithoutOracle(t, "The seed harness compares the immediate index and reports differences with the seed and operation.", func() (*DisambiguateResult, error) {
					return Disambiguate(vault, DisambiguateOptions{Name: filepath.Base(m.to), Target: m.to, Files: m.scope}, actual)
				})
			}

			if err != nil {
				t.Fatalf("%s rejected: %v", m, err)
			}
			if _, err := buildFullStrict(vault, oracle); err != nil {
				t.Fatalf("full build after %s: %v", m, err)
			}
			for i, path := range paths {
				paths[i] = m.movedPath(path)
			}
			if m.command == "add" {
				paths = append(paths, m.to)
			}
			after := readMutationLinks(t, oracle.DBPath)
			check := mutationStepCheck{t: t, m: m, reached: make(map[string]bool)}
			check.linkTargets(paths, before, after)
			got, want := buildSemantics(t, actual.DBPath), buildSemantics(t, oracle.DBPath)
			if !slices.Equal(got, want) {
				mutationOnly, fullOnly := mutationIndexDifference(got, want), mutationIndexDifference(want, got)
				check.violation(
					"index differs from full build after %s\nmutation only: %s\nfull only: %s",
					m, strings.Join(mutationOnly, "\n"), strings.Join(fullOnly, "\n"))
			}
			if check.violated {
				if _, err := buildFullStrict(vault, actual); err != nil {
					t.Fatalf("rebuild after violation: %v", err)
				}
				t.Log("rebuilt the mutation index from disk; continuing")
			} else {
				for reach := range check.reached {
					reached[reach] = true
				}
			}
			before = after
		}
	}
}

type mutationStepCheck struct {
	t        *testing.T
	m        vaultMutation
	reached  map[string]bool
	violated bool
}

func (c *mutationStepCheck) violation(format string, args ...any) {
	c.t.Helper()
	c.violated = true
	c.t.Errorf(format, args...)
}

func (c *mutationStepCheck) linkTargets(paths []string, before, after map[mutationLinkSlot]mutationLink) {
	t, m := c.t, c.m
	remaining := len(after)
	for slot, want := range before {
		oldSlot := slot
		slot.source = m.movedPath(slot.source)
		got, ok := after[slot]
		oldTarget := want.target
		wasPhantom := want.targetType == linkmodel.NodeTypePhantom
		if wasPhantom {
			// The generator's only unresolved links are absolute Markdown
			// paths. The parser identifies the intended path even before
			// a note exists there.
			parsed := linkparse.ParseStrict(want.raw).Links
			if len(parsed) != 1 || !strings.HasPrefix(parsed[0].Target(), "/") {
				t.Fatalf("unexpected unresolved link at %+v: %q", oldSlot, want.raw)
			}
			path := strings.TrimPrefix(parsed[0].Target(), "/")
			if slices.Contains(paths, path) {
				want.target, want.targetType = path, linkmodel.NodeTypeNote
			}
			if ok && got.raw != want.raw {
				c.violation("after %s, unresolved absolute destination was rewritten at %+v: got %q, want %q",
					m, slot, got.raw, want.raw)
			}
		} else {
			want.target = m.movedPath(want.target)
		}
		if !ok || got.kind.String() != want.kind.String() || got.subpath != want.subpath ||
			got.targetType != want.targetType || got.target != want.target {
			c.violation(
				"after %s, link %+v at %+v: got %+v (present=%t), want %+v", m, oldSlot, slot, got, ok, want)
		}
		if !ok {
			continue
		}
		remaining--
		if wasPhantom && got.targetType == linkmodel.NodeTypeNote {
			c.reached[m.command+": phantom promotion"] = true
		}
		if want.raw == got.raw {
			continue
		}
		parsed := linkparse.ParseStrict(want.raw).Links
		basenameLink := len(parsed) == 1 && parsed[0].IsBasename()
		var reach string
		switch {
		case slot.source != oldSlot.source:
			reach = "outgoing link of the moved note"
		case want.target == oldTarget:
			reach = "link to a note that did not move"
			if basenameLink {
				reach = "basename link to a note that did not move"
			}
		case !basenameLink:
			reach = "path link to a moved note"
		case filepath.Base(oldTarget) == filepath.Base(want.target):
			reach = "basename link to a moved note with the same basename"
		default:
			reach = "basename link to a moved note with a new basename"
		}
		command := m.command
		if m.command == "disambiguate" && m.scope != nil {
			command += " --file"
		}
		c.reached[command+": "+reach] = true
		if strings.HasPrefix(want.raw, mutationLinkLabelPrefix) && reach == "path link to a moved note" {
			c.reached[command+": incoming Markdown link with a wikilink label"] = true
		}
	}
	if m.command == "add" {
		for slot := range after {
			if slot.source == m.to {
				remaining--
			}
		}
	}
	if remaining != 0 {
		c.violation("after %s, full build has %d extra link occurrences in existing notes", m, remaining)
	}
}

const mutationLinkLabelPrefix = "[see [["

func planRandomMutation(t *testing.T, random *rand.Rand, command string, pool, paths []string) vaultMutation {
	t.Helper()
	m := vaultMutation{command: command}
	if command == "disambiguate" {
		m.to = paths[random.IntN(len(paths))]
		if random.IntN(2) == 0 {
			m.scope = []string{paths[random.IntN(len(paths))]}
		}
		return m
	}
	if command == "move" && random.IntN(3) == 0 {
		for _, from := range []string{"one", "two"} {
			to := "two"
			if from == to {
				to = "one"
			}
			dirMove := vaultMutation{command: "move-dir", from: from, to: to}
			hasSource, collision := false, false
			for _, path := range paths {
				if dest := dirMove.movedPath(path); dest != path {
					hasSource = true
					collision = collision || slices.Contains(paths, dest)
				}
			}
			if hasSource && !collision {
				return dirMove
			}
		}
	}
	var free []string
	for _, path := range pool {
		if !slices.Contains(paths, path) {
			free = append(free, path)
		}
	}
	m.to = free[random.IntN(len(free))]
	if command == "move" {
		m.from = paths[random.IntN(len(paths))]
	} else {
		m.content = randomMutationNote(t, random, m.to, append(slices.Clone(paths), m.to), pool)
	}
	return m
}

func randomMutationNote(t *testing.T, random *rand.Rand, source string, paths, pool []string) string {
	t.Helper()
	var note strings.Builder
	for i := range 5 {
		target := paths[random.IntN(len(paths))]
		short := filepath.Base(target)
		rel, err := filepath.Rel(filepath.Dir(source), target)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(rel, "../") {
			rel = "./" + rel
		}
		wiki := strings.TrimSuffix(rel, ".md")
		switch random.IntN(3) {
		case 0:
			if name := mutationWikiBasename(target, paths); name != "" {
				wiki = name
			}
		case 1:
			if target != short {
				wiki = strings.TrimSuffix(target, ".md")
			}
		}
		if i == 0 {
			fmt.Fprintf(&note, "---\nrelated: \"[[%s#Heading|related]]\"\n---\n# Heading\n\n", wiki)
			continue
		}
		switch random.IntN(5) {
		case 0:
			fmt.Fprintf(&note, "![[%s#Heading|shown]]\n\n", wiki)
		case 1:
			fmt.Fprintf(&note, "| Note |\n| --- |\n| [[%s#Heading\\|shown]] |\n\n", wiki)
		case 2:
			fmt.Fprintf(&note, "[[%s#Heading]][[%s|again]]\n\n", wiki, wiki)
		default:
			if random.IntN(2) == 0 {
				rel = "/" + target
			}
			fmt.Fprintf(&note, "[shown](%s#Heading)\n\n", mutationMarkdownPath(rel))
		}
	}
	// An explicit path can be missing even when its basename exists elsewhere.
	pending := pool[random.IntN(len(pool))]
	fmt.Fprintf(&note, "[pending](/%s#Heading)\n", mutationMarkdownPath(pending))
	return note.String()
}

func mutationWikiBasename(target string, paths []string) string {
	short := filepath.Base(target)
	for _, path := range paths {
		if filepath.Base(path) == short && path != target && target != short {
			return ""
		}
	}
	return strings.TrimSuffix(short, ".md")
}

func mutationMarkdownPath(path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// Source, line and parser insertion order identify occurrences in a full
// build independently of rewritten text. The parser provides stable ordering
// for adjacent wikilinks and wikilinks inside Markdown labels.
func readMutationLinks(t *testing.T, dbPath string) map[mutationLinkSlot]mutationLink {
	t.Helper()
	db := openTestDB(t, dbPath)
	defer db.Close()
	rows, err := db.Query(`SELECT s.path,e.line_start,COALESCE(t.path,t.node_key),t.type,e.link_type,COALESCE(e.subpath,''),e.raw_link
		FROM edges e JOIN nodes s ON s.id=e.source_id JOIN nodes t ON t.id=e.target_id
		ORDER BY s.path,e.line_start,e.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	links := make(map[mutationLinkSlot]mutationLink)
	ordinals := make(map[mutationLinkSlot]int)
	for rows.Next() {
		var slot mutationLinkSlot
		var link mutationLink
		if err := rows.Scan(&slot.source, &slot.line, &link.target, &link.targetType, &link.kind, &link.subpath, &link.raw); err != nil {
			t.Fatal(err)
		}
		ordinal := ordinals[slot]
		ordinals[slot]++
		slot.ordinal = ordinal
		links[slot] = link
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return links
}

func mutationIndexDifference(left, right []string) []string {
	counts := make(map[string]int)
	for _, row := range right {
		counts[row]++
	}
	var extra []string
	for _, row := range left {
		if counts[row] == 0 {
			extra = append(extra, row)
		} else {
			counts[row]--
		}
	}
	return extra
}
