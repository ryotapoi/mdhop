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

// MentionsEntry selects exactly one note file or phantom name.
type MentionsEntry struct {
	File    string
	Phantom string
}

// MentionsOptions controls name matching, result filtering, and the
// per-direction result size. Partial disables the Latin letter boundary check.
// Path keeps notes matching any glob (phantoms have no path and are kept);
// NoPhantom drops phantoms. Where keeps only notes matching the meta
// conditions, so it also drops phantoms, as in query. Filters apply before
// Limit. A nil Limit returns all. Relations selects the directions to
// compute and return; nil selects both for a note entry and incoming for a
// phantom entry. Sort orders each direction after filtering and before Limit
// as search does. Use a computed field or "meta.<key>", with an optional "-"
// prefix for descending order. Results without the key, including all
// phantoms, go last.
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

// Mention is the first unlinked occurrence of a name in one note. MatchedText
// and Location refer to the file text before NFC normalization.
type Mention struct {
	NodeInfo
	MatchedText string
	Location    LinkLocation
	Excerpt     string
	id          int64
}

// MentionsTotal counts filtered mentions before the limit. A direction that
// is not returned is nil.
type MentionsTotal struct {
	Incoming *int
	Outgoing *int
}

// MentionsResult keeps a direction that is not returned nil: Outgoing for a
// phantom entry and any direction not selected by Relations.
type MentionsResult struct {
	Entry    NodeInfo
	Incoming []Mention
	Outgoing []Mention
	Total    MentionsTotal
}

// Mentions reads the current note bodies to find unlinked occurrences of the
// entry name (incoming) and, for a note entry, of known note and phantom names
// in the entry body (outgoing). Linked nodes, the entry, and hidden notes are
// excluded in both directions.
type MentionsRequest struct {
	entry              MentionsEntry
	opts               MentionsOptions
	order              *sortKey
	incoming, outgoing bool
}

func NewMentionsRequest(entry MentionsEntry, opts MentionsOptions) (MentionsRequest, error) {
	if (entry.File == "") == (entry.Phantom == "") {
		if entry.File == "" {
			return MentionsRequest{}, errors.New("no entry specified: provide --file or --phantom")
		}
		return MentionsRequest{}, errors.New("multiple entry specs: provide exactly one of --file, --phantom")
	}
	if opts.Limit != nil && *opts.Limit <= 0 {
		return MentionsRequest{}, errors.New("limit must be positive")
	}
	if err := validateGlobPatterns(opts.Path); err != nil {
		return MentionsRequest{}, err
	}
	wantIncoming, wantOutgoing, err := mentionDirections(opts.Relations, entry.File != "")
	if err != nil {
		return MentionsRequest{}, err
	}
	key, err := parseSortKey(opts.Sort)
	if err != nil {
		return MentionsRequest{}, err
	}
	opts.Path = slices.Clone(opts.Path)
	opts.Relations = slices.Clone(opts.Relations)
	if opts.Limit != nil {
		opts.Limit = new(*opts.Limit)
	}
	return MentionsRequest{entry: entry, opts: opts, order: &key, incoming: wantIncoming, outgoing: wantOutgoing}, nil
}

func Mentions(vaultPath string, entry MentionsEntry, opts MentionsOptions, locations ...Locations) (*MentionsResult, error) {
	request, err := NewMentionsRequest(entry, opts)
	if err != nil {
		return nil, err
	}
	return request.Run(vaultPath, opts.Where, opts.Filter, locations...)
}

func (request MentionsRequest) Run(vaultPath string, where *WhereClause, filter *QueryFilter, locations ...Locations) (*MentionsResult, error) {
	return request.run(vaultPath, where, filter, linkparse.ParseBody, locations...)
}

type mentionBodyParser func(string, linkmodel.WikilinkMode) iter.Seq[linkparse.BodyParagraph]

func (request MentionsRequest) run(vaultPath string, where *WhereClause, filter *QueryFilter, parseBody mentionBodyParser, locations ...Locations) (*MentionsResult, error) {
	if request.order == nil {
		return nil, errors.New("mentions request is uninitialized")
	}
	entry, opts, key := request.entry, request.opts, *request.order
	opts.Where, opts.Filter = where, filter
	wantIncoming, wantOutgoing := request.incoming, request.outgoing

	tx, closeIndex, err := openReadIndex(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer closeIndex()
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
	var order *mentionOrder
	if key != (sortKey{}) {
		if order, err = loadMentionOrder(tx, key); err != nil {
			return nil, err
		}
	}
	closeIndex()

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
		var total int
		result.Incoming, total = limitMentions(incoming, order, opts.Limit)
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
		var total int
		result.Outgoing, total = limitMentions(outgoing, order, opts.Limit)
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

// Check two-byte prefixes together so names whose prefixes are absent do not
// each require a substring search. One-byte names go straight to first.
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

// mentionDirections validates the selected relations as query does. Outgoing
// is defined only for a note entry, so selecting it for a phantom is an error.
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

// readMentionFile reports ok=false when the indexed file no longer exists.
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

// mentionOrder holds the search --sort value of each note that has the key.
// Computed fields compare as numbers and meta keys by indexdb.CompareSortValues.
type mentionOrder struct {
	numeric bool
	desc    bool
	nums    map[int64]int64
	strs    map[int64]string
}

// loadMentionOrder reads sort values as search does: computed fields for every
// note, and for a meta key the minimum value (maximum when descending).
func loadMentionOrder(db indexdb.Querier, key sortKey) (*mentionOrder, error) {
	o := &mentionOrder{desc: key.desc}
	var q string
	var args []any
	if key.column != "" {
		o.numeric = true
		o.nums = make(map[int64]int64)
		q = fmt.Sprintf("SELECT n.id, %s FROM nodes n WHERE n.type = "+indexdb.NoteType, key.column)
	} else {
		o.strs = make(map[int64]string)
		agg := "MIN"
		if key.desc {
			agg = "MAX"
		}
		q = fmt.Sprintf("SELECT node_id, %s(sort_value) FROM meta WHERE key = ? GROUP BY node_id", agg)
		args = []any{key.metaKey}
	}
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if o.numeric {
			var n int64
			if err := rows.Scan(&id, &n); err != nil {
				return nil, err
			}
			o.nums[id] = n
			continue
		}
		var v indexdb.NullString
		if err := rows.Scan(&id, &v); err != nil {
			return nil, err
		}
		if v.Valid {
			o.strs[id] = v.String
		}
	}
	return o, rows.Err()
}

// compare orders mentions with the key before those without it; ok is false
// when both lack the key or their values are equal.
func (o *mentionOrder) compare(a, b int64) (less, ok bool) {
	var c int
	if o.numeric {
		x, xok := o.nums[a]
		y, yok := o.nums[b]
		if xok != yok {
			return xok, true
		}
		c = cmp.Compare(x, y)
	} else {
		x, xok := o.strs[a]
		y, yok := o.strs[b]
		if xok != yok {
			return xok, true
		}
		c = indexdb.CompareSortValues(x, y)
	}
	if c == 0 {
		return false, false
	}
	return (c < 0) != o.desc, true
}

// limitMentions sorts by order (nil for the default order), then by the
// default order, and keeps at most limit mentions.
func limitMentions(mentions []Mention, order *mentionOrder, limit *int) ([]Mention, int) {
	if mentions == nil {
		mentions = []Mention{}
	}
	sort.Slice(mentions, func(i, j int) bool {
		if order != nil {
			if less, ok := order.compare(mentions[i].id, mentions[j].id); ok {
				return less
			}
		}
		return compareQueryNodes(queryNode{mentions[i].id, mentions[i].NodeInfo}, queryNode{mentions[j].id, mentions[j].NodeInfo}) < 0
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
	// Lowercase first to preserve existing matches such as İ with i.
	r = unicode.ToLower(r)
	if r < utf8.RuneSelf {
		return r
	}
	// SimpleFold cycles in ascending order. Lowercase the minimum to
	// share the ASCII keys for classes such as S, s, and ſ.
	for {
		next := unicode.SimpleFold(r)
		if next <= r {
			return unicode.ToLower(next)
		}
		r = next
	}
}

// mentionSegment maps one NFC normalization segment to the original file.
// Excluded text has a zero starter. Paragraph separators cannot be match
// endpoints, and their rawEnd is the next paragraph's start.
type mentionSegment struct {
	rawStart, rawEnd   int
	foldStart, foldEnd int
	starter            rune
	separator          bool
}

// mentionText is the searchable body of one file. folded is the case-folded
// form of the NFC-normalized body with excluded text replaced by NUL
// barriers. The offset map omits unmasked single-byte ASCII segments, where
// each folded byte advances the raw offset by one.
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
		// Separate paragraphs so a name never spans two of them.
		t.segments = append(t.segments, mentionSegment{
			foldStart: folded.Len(), foldEnd: folded.Len() + 1, separator: true,
		})
		folded.WriteByte(0)
	}
	t.folded = folded.String()
	return t
}

// segmentAt returns the segment containing offset, reconstructing omitted
// ASCII segments from the previous recorded offset.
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

// first returns the earliest occurrence of needle, an already folded name,
// whose range aligns with whole segments and satisfies the letter boundary.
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

// latinJoin reports whether two adjacent segments both start with a Latin
// letter, which places a match boundary in the middle of a Latin word.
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

// mentionBarriers marks bytes blanked by masking, extended over adjacent
// spaces and tabs, so masked spaces cannot match spaces inside a name.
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

// maskURLs blanks email autolinks and text from a "scheme://" or "mailto:"
// prefix to the next whitespace, stopping after a closing '>' if the prefix
// follows '<'.
// It preserves byte offsets and line breaks.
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
		// Compare in place: lower-casing may change byte lengths before i.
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
