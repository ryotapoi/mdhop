package core

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkparse"

	"golang.org/x/text/unicode/norm"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type MentionsEntry struct {
	File    string
	Phantom string
}

type MentionsOptions struct {
	Partial   bool
	Limit     *int
	Filter    *QueryFilter
	Path      []string
	NoPhantom bool
	Where     *WhereClause
	Relations []string
	Sort      string
}

const (
	MentionsIncoming = "incoming"
	MentionsOutgoing = "outgoing"
)

type Mention struct {
	NodeInfo
	MatchedText string
	Location    LinkLocation
	Excerpt     string
	id          int64
}

type MentionsTotal struct {
	Incoming *int
	Outgoing *int
}

type MentionsResult struct {
	Entry    NodeInfo
	Incoming Selection[[]Mention]
	Outgoing Selection[[]Mention]
	Total    MentionsTotal
}

func Mentions(vaultPath string, entry MentionsEntry, opts MentionsOptions, locations ...Locations) (*MentionsResult, error) {
	return mentionsParsedWith(linkparse.ParseBody, vaultPath, entry, opts, locations...)
}

type mentionBodyParser func(string, linkmodel.WikilinkMode) iter.Seq[linkparse.BodyParagraph]

func mentionsParsedWith(parseBody mentionBodyParser, vaultPath string, entry MentionsEntry, opts MentionsOptions, locations ...Locations) (*MentionsResult, error) {
	if (entry.File == "") == (entry.Phantom == "") {
		if entry.File == "" {
			return nil, errors.New("no entry specified: provide --file or --phantom")
		}
		return nil, errors.New("multiple entry specs: provide exactly one of --file, --phantom")
	}
	if opts.Limit != nil && *opts.Limit <= 0 {
		return nil, errors.New("limit must be positive")
	}
	if err := validateGlobPatterns(opts.Path); err != nil {
		return nil, err
	}
	wantIncoming, wantOutgoing, err := mentionDirections(opts.Relations, entry.File != "")
	if err != nil {
		return nil, err
	}
	key, err := parseSortKey(opts.Sort)
	if err != nil {
		return nil, err
	}

	tx, err := openReadIndex(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	mode, err := indexdb.WikilinkMode(tx)
	if err != nil {
		return nil, err
	}

	var entryID int64
	var info NodeInfo
	if entry.File != "" {
		entryID, info, err = findEntryByFile(tx, entry.File)
		if err == nil && info.Type != linkmodel.NodeTypeNote {
			err = fmt.Errorf("mentions requires an indexed note: %s", entry.File)
		}
	} else {
		entryID, info, err = findEntryByPhantom(tx, entry.Phantom)
	}
	if err != nil {
		return nil, err
	}
	linked, err := mentionLinkedIDs(tx, entryID)
	if err != nil {
		return nil, err
	}
	if hook := ConcurrentIndexReplayMentionsLinked; hook != nil {
		if err := hook(tx); err != nil {
			return nil, err
		}
	}
	candidates, err := mentionCandidates(tx, entryID, linked, opts)
	if err != nil {
		return nil, err
	}
	var ranks map[int64]int
	if key != (sortKey{}) {
		if ranks, err = loadMentionRanks(tx, key); err != nil {
			return nil, err
		}
	}
	tx.Close()

	replayPoint("mentions-before-scan")
	diskPaths := newReadVaultDiskPathResolver(vaultPath)
	result := &MentionsResult{Entry: info}

	if wantIncoming {
		needle := mentionFold(info.Name)
		var incoming []Mention
		for _, c := range candidates {
			if c.info.Type != linkmodel.NodeTypeNote {
				continue
			}
			content, ok, err := readMentionFile(diskPaths, c.info.Path)
			if err != nil {
				return nil, err
			}
			if !ok || !strings.Contains(mentionFold(content), needle) {
				continue
			}
			if m, found := newMentionText(content, parseBody(content, mode)).first(needle, opts.Partial); found {
				mention := m.with(c)
				mention.MatchedText = strings.Clone(mention.MatchedText)
				mention.Excerpt = strings.Clone(mention.Excerpt)
				incoming = append(incoming, mention)
			}
		}
		incoming, total := limitMentions(incoming, ranks, opts.Limit)
		result.Incoming = Select(incoming)
		result.Total.Incoming = &total
	}

	if wantOutgoing {
		content, ok, err := readMentionFile(diskPaths, info.Path)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("entry file not found: %s", info.Path)
		}
		outgoing := findOutgoingMentions(content, candidates, opts.Partial, mode, parseBody)
		outgoing, total := limitMentions(outgoing, ranks, opts.Limit)
		result.Outgoing = Select(outgoing)
		result.Total.Outgoing = &total
	}
	return result, nil
}

func findOutgoingMentions(content string, candidates []queryNode, partial bool, mode linkmodel.WikilinkMode, parseBody mentionBodyParser) []Mention {
	if len(candidates) == 0 {
		return nil
	}
	byName := make(map[string][]queryNode)
	for _, c := range candidates {
		key := mentionFold(c.info.Name)
		byName[key] = append(byName[key], c)
	}
	text := newMentionText(content, parseBody(content, mode))
	if len(byName) > 1 {
		dropAbsentMentionPrefixes(text.folded, byName)
	}
	var outgoing []Mention
	for key, nodes := range byName {
		m, found := text.first(key, partial)
		if !found {
			continue
		}
		for _, c := range nodes {
			outgoing = append(outgoing, m.with(c))
		}
	}
	return outgoing
}

func dropAbsentMentionPrefixes(folded string, byName map[string][]queryNode) {
	var seen [1 << 16]bool
	pair := func(a, b byte) uint16 { return uint16(a)<<8 | uint16(b) }
	for i := 1; i < len(folded); i++ {
		seen[pair(folded[i-1], folded[i])] = true
	}
	for key := range byName {
		if len(key) >= 2 && !seen[pair(key[0], key[1])] {
			delete(byName, key)
		}
	}
}

func mentionDirections(relations []string, fileEntry bool) (incoming, outgoing bool, err error) {
	if relations == nil {
		return true, fileEntry, nil
	}
	if len(relations) == 0 {
		return false, false, errors.New("relations: select at least one relation")
	}
	for _, r := range relations {
		var dir *bool
		switch r {
		case MentionsIncoming:
			dir = &incoming
		case MentionsOutgoing:
			dir = &outgoing
		default:
			return false, false, diagnostic.Errorf("relations: unknown relation %q", r)
		}
		if *dir {
			return false, false, diagnostic.Errorf("relations: duplicate relation %q", r)
		}
		*dir = true
	}
	if outgoing && !fileEntry {
		return false, false, errors.New("relations: outgoing requires a --file entry")
	}
	return incoming, outgoing, nil
}

func mentionLinkedIDs(db indexdb.Querier, entryID int64) (map[int64]bool, error) {
	rows, err := db.Query(`SELECT source_id FROM edges WHERE target_id = ? UNION SELECT target_id FROM edges WHERE source_id = ?`, entryID, entryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	linked := make(map[int64]bool)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		linked[id] = true
	}
	return linked, rows.Err()
}

func mentionCandidates(db indexdb.Querier, entryID int64, linked map[int64]bool, opts MentionsOptions) ([]queryNode, error) {
	q := `SELECT id, type, name, COALESCE(path,''), exists_flag FROM nodes WHERE ` + indexdb.In("type", indexdb.NoteType+","+indexdb.PhantomType)
	var args []any
	if opts.Where != nil {
		q += " AND type = " + indexdb.NoteType
		where, values := opts.Where.MetaFilterSQL("id")
		q += where
		args = values
	}
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var nodes []queryNode
	for rows.Next() {
		id, info, err := scanNodeInfoWithID(rows)
		if err != nil {
			return nil, err
		}
		if id == entryID || linked[id] || opts.Filter.IsHidden(info) || mentionFold(info.Name) == "" {
			continue
		}
		if info.Type == linkmodel.NodeTypePhantom && opts.NoPhantom {
			continue
		}
		if info.Type == linkmodel.NodeTypeNote && !pathMatchesFilters(info.Path, opts.Path, nil) {
			continue
		}
		nodes = append(nodes, queryNode{id: id, info: info})
	}
	return nodes, rows.Err()
}

func readMentionFile(diskPaths *vaultDiskPathResolver, path string) (string, bool, error) {
	fullPath, err := diskPaths.existingPath(vaultpath.Normalize(path))
	if err == nil {
		var content []byte
		content, err = disk.ReadFile(fullPath)
		if err == nil {
			return string(content), true, nil
		}
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, disk.ErrNotDirectory) {
		return "", false, nil
	}
	return "", false, err
}

func loadMentionRanks(db indexdb.Querier, key sortKey) (map[int64]int, error) {
	selection, args := orderedSearchSelection("WHERE n.type = "+indexdb.NoteType, nil, key, 0, 0)
	rows, err := db.Query("SELECT n.id"+selection, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ranks := make(map[int64]int)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ranks[id] = len(ranks)
	}
	return ranks, rows.Err()
}

func limitMentions(mentions []Mention, noteRanks map[int64]int, limit *int) ([]Mention, int) {
	if mentions == nil {
		mentions = []Mention{}
	}
	slices.SortFunc(mentions, func(a, b Mention) int {
		aRank, aRanked := noteRanks[a.id]
		bRank, bRanked := noteRanks[b.id]
		if aRanked && bRanked {
			return cmp.Compare(aRank, bRank)
		}
		return compareQueryNodes(queryNode{a.id, a.NodeInfo}, queryNode{b.id, b.NodeInfo})
	})
	total := len(mentions)
	if limit != nil && *limit < total {
		mentions = mentions[:*limit]
	}
	return mentions, total
}

func mentionFold(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return strings.Map(mentionFoldRune, vaultpath.NFC(s))
		}
	}
	return strings.ToLower(s)
}

func mentionFoldRune(r rune) rune {
	r = unicode.ToLower(r)
	if r < utf8.RuneSelf {
		return r
	}
	for {
		next := unicode.SimpleFold(r)
		if next <= r {
			return unicode.ToLower(next)
		}
		r = next
	}
}

type mentionSegment struct {
	rawStart, rawEnd   int
	foldStart, foldEnd int
	starter            rune
	separator          bool
}

type mentionText struct {
	content         string
	folded          string
	firstBodyOffset int
	segments        []mentionSegment
}

type mentionMatch struct {
	text     string
	location LinkLocation
	excerpt  string
}

func (m mentionMatch) with(node queryNode) Mention {
	return Mention{NodeInfo: node.info, MatchedText: m.text, Location: m.location, Excerpt: m.excerpt, id: node.id}
}

func newMentionText(content string, paragraphs iter.Seq[linkparse.BodyParagraph]) *mentionText {
	t := &mentionText{content: content}
	var folded strings.Builder
	for paragraph := range paragraphs {
		raw, base := paragraph.Raw, paragraph.Offset
		barrier := mentionBarriers(raw, maskURLs(paragraph.Masked))
		if len(t.segments) == 0 {
			t.firstBodyOffset = base
		} else {
			t.segments[len(t.segments)-1].rawEnd = base
		}
		for i := 0; i < len(raw); {
			end := i + norm.NFC.NextBoundaryInString(raw[i:], true)
			if end == i+1 && raw[i] < utf8.RuneSelf && !barrier[i] {
				b := raw[i]
				if b >= 'A' && b <= 'Z' {
					b += 'a' - 'A'
				}
				folded.WriteByte(b)
				i = end
				continue
			}
			seg := mentionSegment{rawStart: base + i, rawEnd: base + end, foldStart: folded.Len()}
			seg.starter, _ = utf8.DecodeRuneInString(raw[i:end])
			blocked := false
			for j := i; j < end; j++ {
				blocked = blocked || barrier[j]
			}
			if blocked {
				folded.WriteByte(0)
				seg.starter = 0
			} else {
				folded.WriteString(mentionFold(raw[i:end]))
			}
			seg.foldEnd = folded.Len()
			t.segments = append(t.segments, seg)
			i = end
		}
		t.segments = append(t.segments, mentionSegment{
			foldStart: folded.Len(), foldEnd: folded.Len() + 1, separator: true,
		})
		folded.WriteByte(0)
	}
	t.folded = folded.String()
	return t
}

func (t *mentionText) segmentAt(offset int) mentionSegment {
	if offset < 0 || offset >= len(t.folded) {
		return mentionSegment{separator: true}
	}
	i := sort.Search(len(t.segments), func(i int) bool { return t.segments[i].foldEnd > offset })
	if i < len(t.segments) && t.segments[i].foldStart <= offset {
		return t.segments[i]
	}
	rawStart := t.firstBodyOffset + offset
	if i > 0 {
		prev := t.segments[i-1]
		rawStart = prev.rawEnd + offset - prev.foldEnd
	}
	return mentionSegment{
		rawStart: rawStart, rawEnd: rawStart + 1, foldStart: offset, foldEnd: offset + 1,
		starter: rune(t.folded[offset]),
	}
}

func (t *mentionText) first(needle string, partial bool) (mentionMatch, bool) {
	if needle == "" {
		return mentionMatch{}, false
	}
	for from := 0; ; {
		i := strings.Index(t.folded[from:], needle)
		if i < 0 {
			return mentionMatch{}, false
		}
		start := from + i
		from = start + 1
		first := t.segmentAt(start)
		if first.separator || first.foldStart != start {
			continue
		}
		end := start + len(needle)
		last := t.segmentAt(end - 1)
		if last.separator || last.foldEnd != end {
			continue
		}
		if !partial && (t.latinJoin(start-1, first.starter) || t.latinJoin(end, last.starter)) {
			continue
		}
		return t.match(first.rawStart, last.rawEnd), true
	}
}

func (t *mentionText) latinJoin(neighbor int, starter rune) bool {
	return isLatinLetter(starter) && isLatinLetter(t.segmentAt(neighbor).starter)
}

func isLatinLetter(r rune) bool {
	return unicode.Is(unicode.Latin, r)
}

func (t *mentionText) match(start, end int) mentionMatch {
	lineStart := strings.LastIndexByte(t.content[:start], '\n') + 1
	lineEnd := strings.IndexByte(t.content[start:], '\n')
	if lineEnd < 0 {
		lineEnd = len(t.content)
	} else {
		lineEnd += start
	}
	return mentionMatch{
		text:     t.content[start:end],
		location: LinkLocation{Start: contentPosition(t.content, start), End: contentPosition(t.content, end)},
		excerpt:  strings.TrimSuffix(t.content[lineStart:lineEnd], "\r"),
	}
}

func contentPosition(content string, offset int) LinkPosition {
	lineStart := strings.LastIndexByte(content[:offset], '\n') + 1
	return LinkPosition{
		Line:   strings.Count(content[:offset], "\n") + 1,
		Column: utf8.RuneCountInString(content[lineStart:offset]) + 1,
	}
}

func mentionBarriers(raw, masked string) []bool {
	barrier := make([]bool, len(raw))
	for i := range barrier {
		barrier[i] = i >= len(masked) || masked[i] != raw[i]
	}
	blank := func(i int) bool { return raw[i] == ' ' || raw[i] == '\t' }
	for i := range barrier {
		if !barrier[i] {
			continue
		}
		for j := i - 1; j >= 0 && !barrier[j] && blank(j); j-- {
			barrier[j] = true
		}
		for j := i + 1; j < len(raw) && !barrier[j] && blank(j); j++ {
			barrier[j] = true
		}
	}
	return barrier
}

func maskURLs(text string) string {
	masked := []byte(text)
	blankURL := func(start int) int {
		angled := start > 0 && text[start-1] == '<'
		end := start
		for end < len(text) {
			r, size := utf8.DecodeRuneInString(text[end:])
			if unicode.IsSpace(r) {
				break
			}
			end += size
			if angled && r == '>' {
				break
			}
		}
		for i := start; i < end; i++ {
			masked[i] = ' '
		}
		return end
	}
	for i := 0; i < len(text); {
		if linkparse.MarkdownEscapeAt(text, i) {
			i += 2
			continue
		}
		if text[i] == '<' {
			if link := linkparse.EmailAutolink.FindString(text[i:]); link != "" {
				for j := range len(link) {
					masked[i+j] = ' '
				}
				i += len(link)
				continue
			}
		}
		if len(text)-i >= len("mailto:") && strings.EqualFold(text[i:i+len("mailto:")], "mailto:") {
			i = blankURL(i)
			continue
		}
		if strings.HasPrefix(text[i:], "://") {
			start := i
			for start > 0 && linkparse.IsURISchemeByte(text[start-1]) {
				start--
			}
			for start < i && !linkparse.IsASCIILetter(text[start]) {
				start++
			}
			if start < i && linkparse.IsURIScheme(text[start:i]) {
				i = blankURL(start)
				continue
			}
		}
		i++
	}
	return string(masked)
}
