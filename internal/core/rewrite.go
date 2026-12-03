package core

import (
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
)

// rewriteLinkTypes lists every link type whose target can be rewritten by
// rewrite/move/disambiguate operations.
// frontmatter_path and markdown_reference are intentionally absent: raw path
// values are not link syntax and move plans supported reference definitions separately.
var rewriteLinkTypes = []LinkType{
	LinkTypeWikilink,
	LinkTypeMarkdown,
	LinkTypeFrontmatterWikilink,
}

// isPathLinkType reports whether linkType resolves to a vault path and is
// subject to escape/ambiguity validation. Unlike rewriteLinkTypes, this
// includes frontmatter_path and markdown_reference.
func isPathLinkType(linkType LinkType) bool {
	switch linkType {
	case LinkTypeWikilink, LinkTypeMarkdown, LinkTypeMarkdownReference, LinkTypeFrontmatterWikilink, LinkTypeFrontmatterPath:
		return true
	}
	return false
}

// rewriteBackup holds original file content and metadata for rollback on failure.
type rewriteBackup struct {
	path           string
	fullPath       string
	content        []byte
	perm           os.FileMode
	mtime          time.Time
	writtenInfo    os.FileInfo
	writtenContent []byte
}

type rollbackFailure struct {
	action string
	path   string
	err    error
}

var rereadRewriteFile = readRewriteFile
var rewriteWriteFile = writeFilePreservePerm
var rollbackWriteFile = writeFilePreservePerm
var rewriteTxExec = func(tx dbExecer, query string, args ...any) (sql.Result, error) {
	return tx.Exec(query, args...)
}

// rewriteEntry holds information needed to rewrite a single edge.
type rewriteEntry struct {
	inTable         bool
	edgeID          int64
	rawLink         string
	wikiSyntax      string
	linkType        LinkType
	lineStart       int
	sourcePath      string
	sourceID        int64
	newRawLink      string
	paragraphOffset *int
}

func checkRewriteSourcesFresh(db dbExecer, diskPaths *vaultDiskPathResolver, rewrites []rewriteEntry) error {
	checked := make(map[int64]bool)
	for _, re := range rewrites {
		if checked[re.sourceID] {
			continue
		}
		checked[re.sourceID] = true
		var dbMtime int64
		if err := db.QueryRow("SELECT mtime FROM nodes WHERE id = ?", re.sourceID).Scan(&dbMtime); err != nil {
			return err
		}
		fullPath, err := diskPaths.existingPath(re.sourcePath)
		if err != nil {
			return err
		}
		info, err := os.Stat(fullPath)
		if err != nil {
			return err
		}
		if info.ModTime().Unix() != dbMtime {
			return fmt.Errorf("%w: %s", ErrSourceStale, re.sourcePath)
		}
	}
	return nil
}

type preparedFileRewrite struct {
	vaultPath        string
	path             string
	fullPath         string
	original         []byte
	candidate        []byte
	info             os.FileInfo
	entries          []rewriteEntry
	markdownOverlaps []markdownOverlap
	parsed           parseResult
}

// buildRewritePath constructs the vault-relative rewritten path for a link target.
// Only .md extension is removed (e.g. "A.md" → "A", "image.png" → "image.png").
func buildRewritePath(targetPath string) string {
	if strings.HasSuffix(strings.ToLower(targetPath), ".md") {
		return targetPath[:len(targetPath)-3]
	}
	return targetPath
}

// rewriteRawLink replaces the target in a raw link with the rewritten path.
func rewriteRawLink(rawLink, wikiSyntax string, linkType LinkType, targetPath string, table ...bool) string {
	switch linkType {
	case LinkTypeWikilink, LinkTypeFrontmatterWikilink:
		// rawLink: [[Target]], [[Target|alias]], [[Target#Heading]], [[Target#Heading|alias]]
		parts := splitWikilinkParts(rawLink, wikiSyntax, table...)

		newPath := buildRewritePath(targetPath)
		if !wikilinkRepresentable(newPath, parts.syntaxSubpath, parts.alias, linkType) || len(table) > 0 && table[0] && parts.alias != "" && !tableWikiAliasSafe(newPath+parts.subpath) {
			return ""
		}
		return "[[" + newPath + parts.subpath + parts.alias + "]]"

	case LinkTypeMarkdown:
		// rawLink: [text](url), [text](url#frag)
		tail, ok := markdownRawLinkTail(rawLink)
		if !ok {
			return rawLink
		}

		return tail.rewrite(rawLink, rewriteMarkdownDestination(rawLink[tail.start:tail.end], targetPath))
	}
	return rawLink
}

func rewriteMarkdownDestination(destination, targetPath string) string {
	target, fragment, _ := markdownDestination(destination)
	newPath := buildRewritePath(targetPath)
	if strings.HasSuffix(strings.ToLower(target), ".md") {
		newPath += ".md"
	}
	return encodeMarkdownDestination("/"+strings.TrimPrefix(newPath, "/"), fragment)
}

type missingRewriteLink struct {
	path string
	line int
	raw  string
}

func (e *missingRewriteLink) Error() string {
	return e.DiagnosticError().Error()
}

func (e *missingRewriteLink) DiagnosticError() error {
	return diagnostic.Errorf("could not find planned link in %s at line %d: %q", e.path, e.line, e.raw)
}

func (re rewriteEntry) key() occurrenceKey {
	return occurrenceKey{re.lineStart, re.rawLink, re.linkType, re.inTable, re.wikiSyntax}
}

func (re rewriteEntry) replacementKey() occurrenceKey {
	key := re.key()
	key.raw = re.newRawLink
	key.wikiSyntax = rewrittenWikilinkSyntax(re.rawLink, re.wikiSyntax, re.newRawLink, re.inTable)
	return key
}

func rewrittenWikilinkSyntax(raw, syntax, replacement string, inTable bool) string {
	if syntax == "" || replacement == "" {
		return ""
	}
	parts := splitWikilinkParts(raw, syntax, inTable)
	suffix := len(parts.subpath) + len(parts.alias) + len("]]")
	after := replacement[:len(replacement)-suffix] + syntax[len(syntax)-suffix:]
	return wikiSyntaxIfMasked(replacement, after)
}

type bodyReplacement struct {
	bodyLinkSpan
	index int
	text  string
}

func findBodyReplacements(paragraph bodyParagraph, pending map[occurrenceKey][]int, rewrites []rewriteEntry) ([]bodyReplacement, []markdownOverlap) {
	var replacements []bodyReplacement
	match := func(occ bodyOccurrence) {
		key := occ.key()
		indexes := pending[key]
		if len(indexes) == 0 {
			return
		}
		index := indexes[0]
		if offset := rewrites[index].paragraphOffset; offset != nil && *offset != occ.start {
			return
		}
		pending[key] = indexes[1:]
		replacements = append(replacements, bodyReplacement{occ.bodyLinkSpan, index, rewrites[index].newRawLink})
	}

	for _, occ := range paragraph.occurrences {
		if occ.linkType == LinkTypeWikilink {
			match(occ)
		}
	}
	wikiCount := len(replacements)
	nextWiki := 0
	var labels []markdownOverlap
	for _, occ := range paragraph.occurrences {
		if occ.linkType != LinkTypeMarkdown && occ.linkType != LinkTypeMarkdownReference {
			continue
		}
		if !occ.selfLink {
			for nextWiki < wikiCount && replacements[nextWiki].start <= occ.start {
				nextWiki++
			}
			if nextWiki < wikiCount && replacements[nextWiki].end <= occ.end {
				labels = append(labels, markdownOverlap{
					start: occ.start, original: occ.linkOccur, inLabel: replacements[nextWiki].end <= occ.markdownLabelEnd,
				})
			}
		}
		if occ.linkType == LinkTypeMarkdown {
			match(occ)
		}
	}
	sort.Slice(replacements, func(i, j int) bool { return replacements[i].start < replacements[j].start })
	return replacements, labels
}

func replaceBodyLinks(raw string, replacements []bodyReplacement, rewrites []rewriteEntry, labels []markdownOverlap) (string, error) {
	var result strings.Builder
	end := 0
	pendingLabels := labels
	projectLabelStarts := func(through int) {
		for len(pendingLabels) > 0 && pendingLabels[0].start <= through {
			pendingLabels[0].start += result.Len() - end
			pendingLabels = pendingLabels[1:]
		}
	}
	for len(replacements) > 0 {
		replacement := replacements[0]
		replacements = replacements[1:]
		text := replacement.text
		if len(replacements) > 0 && replacements[0].start < replacement.end {
			oldTail, oldInline := markdownRawLinkTail(raw[replacement.start:replacement.end])
			newTail, newInline := markdownRawLinkTail(text)
			labelEnd := replacement.start + oldTail.open + 1
			var label strings.Builder
			cursor := replacement.start
			for len(replacements) > 0 && replacements[0].start < replacement.end {
				nested := replacements[0]
				if !oldInline || !newInline || nested.start < cursor || nested.end > labelEnd {
					re := rewrites[nested.index]
					return "", diagnostic.Errorf("could not apply overlapping planned link in %s at line %d: %q", re.sourcePath, re.lineStart, re.rawLink)
				}
				label.WriteString(raw[cursor:nested.start])
				label.WriteString(nested.text)
				cursor = nested.end
				replacements = replacements[1:]
			}
			label.WriteString(raw[cursor:labelEnd])
			label.WriteString(text[newTail.open+1:])
			text = label.String()
			rewrites[replacement.index].newRawLink = text
		}
		projectLabelStarts(replacement.start)
		result.WriteString(raw[end:replacement.start])
		result.WriteString(text)
		end = replacement.end
	}
	projectLabelStarts(len(raw))
	result.WriteString(raw[end:])
	return result.String(), nil
}

// writeFilePreservePerm writes data to path with the given permission bits.
// os.WriteFile applies umask on file creation, so os.Chmod is called to
// ensure the exact permission bits are set.
func writeFilePreservePerm(path string, data []byte, perm os.FileMode) error {
	if err := os.WriteFile(path, data, perm); err != nil {
		return err
	}
	return os.Chmod(path, perm)
}

type forwardRewriteConflict struct {
	path  string
	cause error
}

func (e *forwardRewriteConflict) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("could not reread file before rewrite: %s: %v", e.path, e.cause)
	}
	return fmt.Sprintf("file changed before rewrite: %s", e.path)
}

func (e *forwardRewriteConflict) Unwrap() error { return e.cause }

func readRewriteFile(path string) ([]byte, os.FileInfo, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	content, err := io.ReadAll(file)
	return content, info, err
}

func checkRewriteContent(fullPath string, original []byte, preparedInfo os.FileInfo, written []rewriteBackup) ([]byte, os.FileInfo, error) {
	current, info, err := rereadRewriteFile(fullPath)
	conflict := &forwardRewriteConflict{path: fullPath, cause: err}
	if err != nil {
		return nil, nil, conflict
	}
	expected := original
	if len(written) > 0 && os.SameFile(preparedInfo, info) {
		first := true
		for _, prior := range written {
			if !os.SameFile(prior.writtenInfo, info) {
				continue
			}
			if first {
				if !bytes.Equal(original, prior.content) {
					return nil, nil, conflict
				}
				first = false
			}
			expected = prior.writtenContent
		}
	}
	if !bytes.Equal(current, expected) {
		return nil, nil, conflict
	}
	return expected, info, nil
}

type rollbackContentConflict struct{ cause error }

func (e *rollbackContentConflict) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("could not verify file before rollback: %v", e.cause)
	}
	return "file changed before rollback"
}

func (e *rollbackContentConflict) Unwrap() error { return e.cause }

func writeRollbackContent(vaultPath, fullPath string, backup rewriteBackup) error {
	if err := validateVaultWritePath(vaultPath, fullPath); err != nil {
		return &rollbackContentConflict{cause: err}
	}
	current, err := os.ReadFile(fullPath)
	if err != nil {
		return &rollbackContentConflict{cause: err}
	}
	if bytes.Equal(current, backup.content) {
		return nil
	}
	if !bytes.Equal(current, backup.writtenContent) {
		return &rollbackContentConflict{}
	}
	return rollbackWriteFile(fullPath, backup.content, backup.perm)
}

func restoreBackupFiles(vaultPath string, backups []rewriteBackup) []rollbackFailure {
	var failures []rollbackFailure
	for i := len(backups) - 1; i >= 0; i-- {
		fb := backups[i]
		err := writeRollbackContent(vaultPath, fb.fullPath, fb)
		if err == nil {
			err = os.Chtimes(fb.fullPath, time.Time{}, fb.mtime)
		}
		if err != nil {
			failures = append(failures, rollbackFailure{
				action: "restore",
				path:   fb.path,
				err:    err,
			})
			if _, conflict := err.(*rollbackContentConflict); conflict {
				break
			}
		}
	}
	return failures
}

type failedMutationRollback struct {
	cause    error
	failures []rollbackFailure
}

func (e *failedMutationRollback) Unwrap() error { return e.cause }

func wrapRollbackFailures(primary error, failures []rollbackFailure) error {
	if primary == nil || len(failures) == 0 {
		return primary
	}

	return &failedMutationRollback{cause: primary, failures: failures}
}

func (e *failedMutationRollback) Error() string {
	parts := make([]string, 0, len(e.failures))
	for _, failure := range e.failures {
		parts = append(parts, fmt.Sprintf("could not %s %s: %v", failure.action, failure.path, failure.err))
	}
	return fmt.Sprintf("%v; rollback failed: %s. Manually resolve vault state, then run `mdhop build` to rebuild the index", e.cause, strings.Join(parts, "; "))
}

// prepareFileRewrites reads and validates every candidate before a caller can
// write any file. The candidate is also the exact content later written, and
// composed raw links are copied back to rewrites for DB updates and reports.
func prepareFileRewrites(vaultPath string, rewrites []rewriteEntry) ([]preparedFileRewrite, error) {
	groups := make(map[string][]int)
	for i, re := range rewrites {
		if re.newRawLink == "" {
			return nil, diagnostic.Errorf("cannot preserve wikilink destination while rewriting %q", re.rawLink)
		}
		groups[re.sourcePath] = append(groups[re.sourcePath], i)
	}
	diskPaths := newVaultDiskPathResolver(vaultPath)
	sourcePaths := make([]string, 0, len(groups))
	for sourcePath := range groups {
		sourcePaths = append(sourcePaths, sourcePath)
	}
	sort.Strings(sourcePaths)

	prepared := make([]preparedFileRewrite, 0, len(sourcePaths))
	for _, sourcePath := range sourcePaths {
		fullPath, err := diskPaths.writablePath(sourcePath)
		if err != nil {
			return nil, err
		}
		content, info, err := readRewriteFile(fullPath)
		if err != nil {
			return nil, err
		}
		entries := make([]rewriteEntry, 0, len(groups[sourcePath]))
		for _, index := range groups[sourcePath] {
			entries = append(entries, rewrites[index])
		}
		candidate, err := rewriteContentCandidate(content, entries)
		if err != nil {
			return nil, err
		}
		for i, index := range groups[sourcePath] {
			rewrites[index].newRawLink = entries[i].newRawLink
		}
		prepared = append(prepared, preparedFileRewrite{vaultPath: vaultPath, path: sourcePath, fullPath: fullPath, original: content, candidate: candidate.content, info: info, entries: entries, markdownOverlaps: candidate.markdownOverlaps})
	}
	return prepared, nil
}

type rewriteCandidate struct {
	content          []byte
	markdownOverlaps []markdownOverlap
}

// rewriteContentCandidate also updates planned Markdown raw links when their
// original labels contain independently rewritten wikilinks.
func rewriteContentCandidate(content []byte, rewrites []rewriteEntry) (rewriteCandidate, error) {
	pending := make(map[occurrenceKey][]int)
	for i, re := range rewrites {
		if re.newRawLink == "" {
			return rewriteCandidate{}, diagnostic.Errorf("cannot preserve wikilink destination while rewriting %q", re.rawLink)
		}
		if re.linkType != LinkTypeFrontmatterWikilink {
			key := re.key()
			pending[key] = append(pending[key], i)
		}
	}
	candidate, err := rewriteFrontmatterCandidate(content, rewrites)
	if err != nil {
		return rewriteCandidate{}, err
	}
	if len(pending) == 0 {
		return rewriteCandidate{content: candidate}, nil
	}
	text := string(candidate)
	lines := strings.Split(text, "\n")
	fmEnd := frontmatterEnd(lines)
	blocks := scanBodyBlocks(text, lines, fmEnd, nil)
	definitionsChanged := false
	for _, def := range blocks.definitions {
		key := occurrenceKey{line: def.line, raw: def.raw, kind: LinkTypeMarkdownReference}
		if matches := pending[key]; len(matches) > 0 {
			replacement := rewrites[matches[0]].newRawLink
			lines[def.line-1] = replacement + lines[def.line-1][len(def.raw):]
			pending[key] = matches[1:]
			definitionsChanged = true
		}
	}
	if definitionsChanged {
		text = strings.Join(lines, "\n")
		blocks = scanBodyBlocks(text, lines, fmEnd, nil)
	}
	var result strings.Builder
	var markdownOverlaps []markdownOverlap
	end := 0
	for paragraph := range parseBodyBlocks(blocks) {
		replacements, labels := findBodyReplacements(paragraph, pending, rewrites)
		if len(replacements) == 0 {
			continue
		}
		rewritten, err := replaceBodyLinks(paragraph.raw, replacements, rewrites, labels)
		if err != nil {
			return rewriteCandidate{}, err
		}
		result.WriteString(text[end:paragraph.offset])
		for i := range labels {
			labels[i].start += result.Len()
		}
		markdownOverlaps = append(markdownOverlaps, labels...)
		result.WriteString(rewritten)
		end = paragraph.offset + len(paragraph.raw)
	}
	for _, re := range rewrites {
		key := re.key()
		if len(pending[key]) > 0 {
			return rewriteCandidate{}, &missingRewriteLink{re.sourcePath, re.lineStart, re.rawLink}
		}
	}
	result.WriteString(text[end:])
	parseRewrittenMarkdownOverlaps(result.String(), markdownOverlaps)
	return rewriteCandidate{content: []byte(result.String()), markdownOverlaps: markdownOverlaps}, nil
}

func verifySavedFileRewrites(prepared []preparedFileRewrite) error {
	for _, file := range prepared {
		if err := verifySavedRewrite(file.path, file.fullPath, file.candidate); err != nil {
			return err
		}
	}
	return nil
}

func verifySavedRewrite(path, fullPath string, candidate []byte) error {
	saved, err := os.ReadFile(fullPath)
	if err != nil {
		return fmt.Errorf("could not verify saved link rewrites in %s: %w", path, err)
	}
	if !bytes.Equal(saved, candidate) {
		return fmt.Errorf("could not verify saved link rewrites in %s: file changed before index commit", path)
	}
	return nil
}

func applyPreparedFileRewrites(prepared []preparedFileRewrite) (map[int64]fileSignature, []rewriteBackup, []rollbackFailure, error) {
	newSignatures := make(map[int64]fileSignature)
	for _, file := range prepared {
		if err := validateVaultWritePath(file.vaultPath, file.fullPath); err != nil {
			return nil, nil, nil, err
		}
	}

	var written []rewriteBackup
	for _, file := range prepared {
		current, info, err := checkRewriteContent(file.fullPath, file.original, file.info, written)
		if err != nil {
			return nil, nil, restoreBackupFiles(file.vaultPath, written), err
		}
		backup := rewriteBackup{path: file.path, fullPath: file.fullPath, content: current, perm: file.info.Mode().Perm(), mtime: file.info.ModTime(), writtenInfo: info, writtenContent: file.candidate}
		written = append(written, backup)
		if err := rewriteWriteFile(file.fullPath, file.candidate, backup.perm); err != nil {
			return nil, nil, restoreBackupFiles(file.vaultPath, written), err
		}

		info, err = os.Stat(file.fullPath)
		if err != nil {
			return nil, nil, restoreBackupFiles(file.vaultPath, written), err
		}
		sourceID := file.entries[0].sourceID
		newSignatures[sourceID] = signatureOf(info)
	}

	return newSignatures, written, nil, nil
}

// isBasenameRawLink checks if a raw_link represents a basename link (no path separators).
func isBasenameRawLink(rawLink, wikiSyntax string, linkType LinkType, table ...bool) bool {
	switch linkType {
	case LinkTypeWikilink, LinkTypeFrontmatterWikilink:
		// raw_link is like "[[Target]]" or "[[Target|alias]]" or "[[Target#heading]]"
		inner := splitWikilinkParts(rawLink, wikiSyntax, table...).target
		// Empty target means self-link like [[#Heading]], not a basename link.
		if inner == "" {
			return false
		}
		return !strings.Contains(inner, "/")
	case LinkTypeFrontmatterPath:
		// raw_link is the raw frontmatter value; reuse the parser's
		// classification so both stay in sync. Only diagnose reaches this
		// case: rewrite-side callers filter edges by rewriteLinkTypes,
		// which excludes frontmatter_path (raw values are not rewritable).
		occ, ok := frontmatterPathOccur(rawLink, 0)
		return ok && occ.isBasename
	}
	return false
}
