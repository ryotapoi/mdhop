package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type mutationLinkSlot struct {
	source  string
	line    int
	ordinal int
}

type mutationLink struct {
	target     string
	kind       LinkType
	targetType NodeType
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

// Backlog tasks whose counterexamples the generator can reproduce. The label
// construct is generated in three of four seeds and only violations of exactly the tracked
// shape are excluded, so its successful rewrites stay checked. The backtick
// construct never rewrites without a violation, so only replay mode adds it.
// Replay mode also reports the excluded violations as failures. Remove a
// construct's exclusion and seeds once its task is fixed or decided.
const (
	mutationLinkLabelTask    = "書き換え対象の wikilink を表示に含む Markdown リンクの扱いを決める"
	mutationLinkBacktickTask = "バッククォートを直書きした Markdown fragment の移動時の扱いを決める"
)

// regularMutationSeeds run in the regular suite. Together they reach every
// entry of requiredMutationReaches.
const regularMutationSeeds = 32

// knownMutationLinkSeeds reproduce each tracked task in replay mode: seed 29
// (label, add), seed 305 (label, disambiguate) and seed 2 (backtick, move).
var knownMutationLinkSeeds = []uint64{29, 305, 2}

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

func replayKnownMutationLinkViolations() bool {
	return os.Getenv("MDHOP_REPLAY_MUTATION_LINK_COUNTEREXAMPLES") == "1"
}

type mutationSweep struct {
	replay             bool
	reached            map[string]bool
	known              map[string]bool
	staleLabelRejected bool
}

// Each seed is an independent subtest. After a violating step the mutation
// index is rebuilt from disk and later steps are still checked, so a known
// violation does not end the sequence. Replay mode keeps the stale index
// after a label counterexample instead, so the breakage it causes in later
// steps stays visible.
func TestRandomMutationLinks(t *testing.T) {
	sweep := mutationSweep{replay: replayKnownMutationLinkViolations(), reached: make(map[string]bool), known: make(map[string]bool)}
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
	}
	if sweep.replay {
		for _, seed := range knownMutationLinkSeeds {
			if !slices.Contains(seeds, seed) {
				seeds = append(seeds, seed)
			}
		}
	}
	ran := 0
	for _, seed := range seeds {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			ran++
			checkMutationSequence(t, seed, &sweep)
		})
	}
	if ran != len(seeds) {
		return // A -run filter selected some seeds; totals do not apply.
	}
	reached := slices.Sorted(maps.Keys(sweep.reached))
	t.Logf("reached rewrite paths:\n%s", strings.Join(reached, "\n"))
	if len(seeds) < regularMutationSeeds {
		t.Logf("fewer seeds than the regular suite; required rewrite paths are not checked")
	} else {
		for _, reach := range requiredMutationReaches {
			if !sweep.reached[reach] {
				t.Errorf("no seed reached %q", reach)
			}
		}
	}
	if sweep.replay && !sweep.staleLabelRejected {
		t.Error("no seed reached a move rejected for a stale Markdown label")
	}
	if sweep.replay {
		for _, task := range []string{mutationLinkLabelTask, mutationLinkBacktickTask} {
			if !sweep.known[task] {
				t.Errorf("known counterexample no longer reproduces: %s; remove its construct and seeds if the task is done", task)
			}
		}
	}
}

func checkMutationSequence(t *testing.T, seed uint64, sweep *mutationSweep) {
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
			// Draw the backtick values in every mode so replay runs the
			// same sequence with only that construct added.
			target := paths[random.IntN(len(paths))]
			switch seed % 4 {
			case 0, 1, 3:
				outer := paths[random.IntN(len(paths))]
				wiki := mutationWikiBasename(target, paths)
				if wiki == "" {
					wiki = strings.TrimSuffix(target, ".md")
				}
				// mutationLinkLabelTask
				content += fmt.Sprintf("\n[see [[%s]]](%s)\n", wiki, mutationMarkdownPath("/"+outer))
			case 2:
				if sweep.replay { // mutationLinkBacktickTask
					content += fmt.Sprintf("\n[shown](%s#`Heading`)\n", mutationMarkdownPath("/"+target))
				}
			}
		}
		buildTestWrite(t, vault, path, content)
		t.Logf("initial %s: %q", path, content)
	}
	if _, err := BuildFull(vault, actual); err != nil {
		t.Fatalf("initial full build: %v", err)
	}
	before := readMutationLinks(t, actual.DBPath)
	// labelStale records that replay kept a stale outer label link in the
	// mutation index, so later steps can show what that stale state breaks.
	labelStale := false
	commands := []string{"move", "add", "disambiguate"}
	for round := range 3 {
		random.Shuffle(len(commands), func(i, j int) { commands[i], commands[j] = commands[j], commands[i] })
		for offset, command := range commands {
			m := planRandomMutation(t, random, command, pool, paths)
			t.Logf("step %d: %s", round*len(commands)+offset+1, m)
			var staleLabels map[mutationLinkSlot]mutationLink
			var missingLabels []missingRewriteLink
			if labelStale && (m.command == "move" || m.command == "move-dir") {
				staleLabels = movingStaleLabelTargets(m, readMutationLinks(t, actual.DBPath), before)
				for slot, link := range staleLabels {
					if m.movedPath(slot.source) == slot.source {
						missingLabels = append(missingLabels, missingRewriteLink{slot.source, slot.line, link.raw})
					}
				}
			}
			var filesBefore map[string]string
			var indexBefore []byte
			if len(missingLabels) > 0 {
				filesBefore = snapshotMutationVault(t, vault)
				indexBefore = mustReadFile(t, actual.DBPath)
			}
			var err error
			switch m.command {
			case "move":
				_, err = Move(vault, MoveOptions{From: m.from, To: m.to}, actual)
			case "move-dir":
				_, err = MoveDir(vault, MoveDirOptions{FromDir: m.from, ToDir: m.to}, actual)
			case "add":
				t.Logf("new %s: %q", m.to, m.content)
				buildTestWrite(t, vault, m.to, m.content)
				_, err = Add(vault, AddOptions{Files: []string{m.to}, AutoDisambiguate: true}, actual)
			case "disambiguate":
				_, err = Disambiguate(vault, DisambiguateOptions{Name: filepath.Base(m.to), Target: m.to, Files: m.scope}, actual)
			}

			if len(missingLabels) > 0 {
				var missing *missingRewriteLink
				if !errors.As(err, &missing) || !slices.Contains(missingLabels, *missing) {
					t.Fatalf("%s should reject a stale Markdown label %v, got %v%s", m, missingLabels, err, unknownMutationSuffix(sweep))
				}
				assertUnchangedRewriteIndex(t, actual.DBPath, indexBefore)
				assertPathAbsent(t, actual.DBPath+mutationRecordSuffix)
				if !maps.Equal(filesBefore, snapshotMutationVault(t, vault)) {
					t.Fatalf("%s changed the vault after rejecting a stale Markdown label%s", m, unknownMutationSuffix(sweep))
				}
				sweep.staleLabelRejected = true
				t.Logf("%s rejected a stale Markdown label and preserved the vault and index: %v", m, err)
				if _, err := BuildFull(vault, actual); err != nil {
					t.Fatalf("rebuild after stale label rejection: %v%s", err, unknownMutationSuffix(sweep))
				}
				labelStale = false
				continue
			}

			if err != nil {
				t.Fatalf("%s rejected: %v%s", m, err, unknownMutationSuffix(sweep))
			}
			if _, err := BuildFull(vault, oracle); err != nil {
				t.Fatalf("full build after %s: %v%s", m, err, unknownMutationSuffix(sweep))
			}
			for i, path := range paths {
				paths[i] = m.movedPath(path)
			}
			if m.command == "add" {
				paths = append(paths, m.to)
			}
			after := readMutationLinks(t, oracle.DBPath)
			check := mutationStepCheck{t: t, m: m, sweep: sweep, staleLabels: staleLabels, reached: make(map[string]bool)}
			check.linkTargets(paths, before, after)
			got, want := buildSemantics(t, actual.DBPath), buildSemantics(t, oracle.DBPath)
			if !slices.Equal(got, want) {
				mutationOnly, fullOnly := mutationIndexDifference(got, want), mutationIndexDifference(want, got)
				check.violation(knownMutationIndexTask(mutationOnly, fullOnly),
					"index differs from full build after %s\nmutation only: %s\nfull only: %s",
					m, strings.Join(mutationOnly, "\n"), strings.Join(fullOnly, "\n"))
			}
			switch {
			case !check.violated:
				// Only steps without violations count as reaching a path.
				for reach := range check.reached {
					sweep.reached[reach] = true
				}
				// The mutation index matched the full build, so no stale
				// label link remains to explain later violations.
				labelStale = false
			case sweep.replay && !check.unknown && check.known[mutationLinkLabelTask]:
				// Keep the stale index so later steps reproduce the
				// follow-on breakage of the label task.
				labelStale = true
				t.Logf("kept the stale mutation index after a known label counterexample")
			default:
				// Continue from the files on disk so later steps are checked
				// without the earlier violation.
				if _, err := BuildFull(vault, actual); err != nil {
					t.Fatalf("rebuild after violation: %v", err)
				}
				labelStale = false
				t.Logf("rebuilt the mutation index from disk; continuing")
			}
			before = after
		}
	}
}

type mutationStepCheck struct {
	t           *testing.T
	m           vaultMutation
	sweep       *mutationSweep
	staleLabels map[mutationLinkSlot]mutationLink
	reached     map[string]bool
	violated    bool
	unknown     bool
	known       map[string]bool
}

// violation reports a rule violation. A violation of a tracked shape names
// its backlog task; it fails only in replay mode and is logged otherwise.
func (c *mutationStepCheck) violation(task string, format string, args ...any) {
	c.violated = true
	if task == "" {
		c.unknown = true
	} else {
		if c.known == nil {
			c.known = make(map[string]bool)
		}
		c.known[task] = true
	}
	message := fmt.Sprintf(format, args...)
	switch {
	case task != "" && c.sweep.replay:
		c.sweep.known[task] = true
		c.t.Error(message + "\nknown counterexample: " + task)
	case task != "":
		c.sweep.known[task] = true
		c.t.Log(message + "\nexcluded known counterexample: " + task)
	default:
		c.t.Error(message + unknownMutationSuffix(c.sweep))
	}
}

// unknownMutationSuffix marks replay failures that match no tracked task.
func unknownMutationSuffix(sweep *mutationSweep) string {
	if sweep.replay {
		return "\nnot a known counterexample"
	}
	return ""
}

func (c *mutationStepCheck) linkTargets(paths []string, before, after map[mutationLinkSlot]mutationLink) {
	t, m := c.t, c.m
	remaining := len(after)
	for slot, want := range before {
		oldSlot := slot
		slot.source = m.movedPath(slot.source)
		got, ok := after[slot]
		oldTarget := want.target
		wasPhantom := want.targetType == NodeTypePhantom
		if wasPhantom {
			// The generator's only unresolved links are absolute Markdown
			// paths. The parser identifies the intended path even before
			// a note exists there.
			parsed := parseLinks(want.raw).Links
			if len(parsed) != 1 || !strings.HasPrefix(parsed[0].target, "/") {
				t.Fatalf("unexpected unresolved link at %+v: %q", oldSlot, want.raw)
			}
			path := strings.TrimPrefix(parsed[0].target, "/") + ".md"
			if slices.Contains(paths, path) {
				want.target, want.targetType = path, NodeTypeNote
			}
			if ok && got.raw != want.raw {
				c.violation("", "after %s, unresolved absolute destination was rewritten at %+v: got %q, want %q",
					m, slot, got.raw, want.raw)
			}
		} else {
			want.target = m.movedPath(want.target)
		}
		if !ok || got.kind != want.kind || got.subpath != want.subpath ||
			got.targetType != want.targetType || got.target != want.target {
			task := knownMutationLinkTask(ok, got, want)
			if stale, known := c.staleLabels[oldSlot]; known && oldSlot.source != slot.source &&
				ok && got.kind == want.kind && got.subpath == want.subpath &&
				got.targetType == NodeTypePhantom && got.target == phantomKey(basename(stale.target)) &&
				strings.HasPrefix(got.raw, mutationLinkLabelPrefix) && sameMarkdownDestination(got.raw, stale.raw) {
				task = mutationLinkLabelTask
			}
			c.violation(task,
				"after %s, link %+v at %+v: got %+v (present=%t), want %+v", m, oldSlot, slot, got, ok, want)
		}
		if !ok {
			continue
		}
		remaining--
		if wasPhantom && got.targetType == NodeTypeNote {
			c.reached[m.command+": phantom promotion"] = true
		}
		if want.raw == got.raw {
			continue
		}
		parsed := parseLinks(want.raw).Links
		basenameLink := len(parsed) == 1 && parsed[0].isBasename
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
		c.violation("", "after %s, full build has %d extra link occurrences in existing notes", m, remaining)
	}
}

const mutationLinkLabelPrefix = "[see [["

// knownMutationLinkTask matches a resolved link whose only change is the
// subpath of a Markdown link with a literal backtick fragment.
func knownMutationLinkTask(present bool, got, want mutationLink) string {
	if !present || got.kind != want.kind || got.target != want.target || got.targetType != want.targetType {
		return ""
	}
	if want.kind == LinkTypeMarkdown && strings.Contains(want.raw, "#`Heading`)") {
		return mutationLinkBacktickTask
	}
	return ""
}

func movingStaleLabelTargets(m vaultMutation, indexed, onDisk map[mutationLinkSlot]mutationLink) map[mutationLinkSlot]mutationLink {
	stale := make(map[mutationLinkSlot]mutationLink)
	for slot, old := range indexed {
		if old.kind != LinkTypeMarkdown || old.targetType != NodeTypeNote ||
			m.movedPath(old.target) == old.target ||
			!strings.HasPrefix(old.raw, mutationLinkLabelPrefix) {
			continue
		}
		actual, exists := onDisk[slot]
		if !exists || actual.raw == old.raw || !strings.HasPrefix(actual.raw, mutationLinkLabelPrefix) {
			continue
		}
		if !sameMarkdownDestination(old.raw, actual.raw) {
			continue
		}
		actual.raw = old.raw
		if old == actual {
			stale[slot] = old
		}
	}
	return stale
}

func sameMarkdownDestination(a, b string) bool {
	left, right := markdownInlineDelimiter(a), markdownInlineDelimiter(b)
	return left >= 0 && right >= 0 && a[left:] == b[right:]
}

func snapshotMutationVault(t *testing.T, vault string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	err := filepath.WalkDir(vault, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			files[path+string(filepath.Separator)] = ""
		} else {
			files[path] = string(mustReadFile(t, path))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Edge rows of buildSemantics: source, target, link_type, raw_link,
// frontmatter_key, reference_target, in_table, subpath, line_start, line_end.
const (
	mutationEdgeColumns       = 10
	mutationEdgeRawColumn     = 3
	mutationEdgeSubpathColumn = 7
)

// knownMutationIndexTask requires every differing row to match a tracked shape.
func knownMutationIndexTask(mutationOnly, fullOnly []string) string {
	if len(mutationOnly) == 0 || len(mutationOnly) != len(fullOnly) {
		return ""
	}
	used := make([]bool, len(fullOnly))
	task := ""
	for _, row := range mutationOnly {
		matched := ""
		for j, other := range fullOnly {
			if used[j] {
				continue
			}
			if pairTask := knownMutationRowPair(row, other); pairTask != "" && (task == "" || pairTask == task) {
				used[j], matched = true, pairTask
				break
			}
		}
		if matched == "" {
			return ""
		}
		task = matched
	}
	return task
}

// knownMutationRowPair accepts an outer label link whose stale raw_link keeps
// the old wikilink but the same destination, or a backtick fragment link whose
// subpath alone differs.
func knownMutationRowPair(mutationRow, fullRow string) string {
	var got, want []any
	if json.Unmarshal([]byte(mutationRow), &got) != nil || json.Unmarshal([]byte(fullRow), &want) != nil ||
		len(got) != mutationEdgeColumns || len(want) != mutationEdgeColumns || got[2] != string(LinkTypeMarkdown) {
		return ""
	}
	var differ []int
	for i := range got {
		if !reflect.DeepEqual(got[i], want[i]) {
			differ = append(differ, i)
		}
	}
	gotRaw, _ := got[mutationEdgeRawColumn].(string)
	wantRaw, _ := want[mutationEdgeRawColumn].(string)
	switch {
	case slices.Equal(differ, []int{mutationEdgeRawColumn}) &&
		strings.HasPrefix(gotRaw, mutationLinkLabelPrefix) && strings.HasPrefix(wantRaw, mutationLinkLabelPrefix):
		_, gotDestination, _ := strings.Cut(gotRaw, "]](")
		_, wantDestination, _ := strings.Cut(wantRaw, "]](")
		if gotDestination != "" && gotDestination == wantDestination {
			return mutationLinkLabelTask
		}
	case slices.Equal(differ, []int{mutationEdgeSubpathColumn}) &&
		(strings.Contains(gotRaw, "#`Heading`)") || strings.Contains(gotRaw, "#%60Heading%60)")):
		return mutationLinkBacktickTask
	}
	return ""
}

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
