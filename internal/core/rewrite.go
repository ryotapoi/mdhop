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
)

// rewriteLinkTypes lists every link type whose target can be rewritten by
// rewrite/move/disambiguate operations.
// frontmatter_path and markdown_reference are intentionally absent: raw path
// values are not link syntax, and reference definitions are not rewritten.
var rewriteLinkTypes = []LinkType{
	LinkTypeWikilink,
	LinkTypeMarkdown,
	LinkTypeFrontmatterWikilink,
}

// isPathLinkType reports whether linkType resolves to a vault path and is
// subject to escape/ambiguity validation. Unlike rewriteLinkTypes, this
// includes frontmatter_path and markdown_reference (validated but not rewritable).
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
	inTable    bool
	edgeID     int64
	rawLink    string
	linkType   LinkType
	lineStart  int
	sourcePath string
	sourceID   int64
	newRawLink string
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
	vaultPath string
	path      string
	fullPath  string
	original  []byte
	candidate []byte
	info      os.FileInfo
	entries   []rewriteEntry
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
func rewriteRawLink(rawLink string, linkType LinkType, targetPath string, table ...bool) string {
	switch linkType {
	case LinkTypeWikilink, LinkTypeFrontmatterWikilink:
		// rawLink: [[Target]], [[Target|alias]], [[Target#Heading]], [[Target#Heading|alias]]
		parts := splitWikilinkParts(rawLink, table...)

		newPath := buildRewritePath(targetPath)
		if !wikilinkRepresentable(newPath, parts.subpath, parts.alias, linkType) || len(table) > 0 && table[0] && parts.alias != "" && !tableWikiAliasSafe(newPath+parts.subpath) {
			return ""
		}
		return "[[" + newPath + parts.subpath + parts.alias + "]]"

	case LinkTypeMarkdown:
		// rawLink: [text](url), [text](url#frag)
		start := markdownInlineDelimiter(rawLink)
		if start < 0 {
			return rawLink
		}
		textPart := rawLink[:start+2] // "[text]("
		urlPart := rawLink[start+2:]
		urlPart = strings.TrimSuffix(urlPart, ")")

		target, frag, _ := markdownDestination(urlPart)
		hasMdExt := strings.HasSuffix(strings.ToLower(target), ".md")
		newPath := buildRewritePath(targetPath)
		if hasMdExt {
			newPath += ".md"
		}
		return textPart + encodeMarkdownDestination("/"+strings.TrimPrefix(newPath, "/"), frag) + ")"
	}
	return rawLink
}

// replaceBodyLink rewrites matching raw links outside inline code. Markdown
// matches must start at a disjoint bracket span, outside wikilinks and labels.
func replaceBodyLink(line, old, new string, linkType LinkType) string {
	return replaceBodyLinks(line, []rewriteEntry{{rawLink: old, newRawLink: new, linkType: linkType}})
}

type bodyLinkSpan struct {
	start, end int
}

// replaceBodyLinks finds every target in the original line before emitting any
// replacements, so generated links cannot become targets of later rewrites.
func replaceBodyLinks(line string, rewrites []rewriteEntry) string {
	// Markdown labels may contain independently indexed wikilinks. Compose
	// those updates from the original label before emitting the outer span, and
	// keep its planned raw link in sync for DB updates and rewrite reports.
	var wikiRewrites []rewriteEntry
	for _, re := range rewrites {
		if re.linkType == LinkTypeWikilink {
			wikiRewrites = append(wikiRewrites, re)
		}
	}
	if len(wikiRewrites) > 0 {
		for i, re := range rewrites {
			if re.linkType != LinkTypeMarkdown {
				continue
			}
			oldDelimiter := markdownInlineDelimiter(re.rawLink)
			newDelimiter := markdownInlineDelimiter(re.newRawLink)
			if oldDelimiter >= 0 && newDelimiter >= 0 {
				var nested []rewriteEntry
				for _, wiki := range wikiRewrites {
					if wiki.lineStart > 0 {
						wiki.lineStart -= re.lineStart - 1
						if wiki.lineStart < 1 {
							continue
						}
					}
					nested = append(nested, wiki)
				}
				prefix := replaceBodyLinks(re.rawLink[:oldDelimiter+2], nested)
				rewrites[i].newRawLink = prefix + re.newRawLink[newDelimiter+2:]
			}
		}
	}
	type replacement struct {
		bodyLinkSpan
		text string
	}
	var replacements []replacement
	for _, re := range rewrites {
		for _, span := range bodyLinkSpans(line, re.rawLink, re.linkType) {
			if re.lineStart == 0 || 1+strings.Count(line[:span.start], "\n") == re.lineStart {
				replacements = append(replacements, replacement{span, bodyLinkReplacement(re, line[span.start:span.end])})
			}
		}
	}
	sort.SliceStable(replacements, func(i, j int) bool {
		return replacements[i].start < replacements[j].start
	})
	var result strings.Builder
	end := 0
	for _, replacement := range replacements {
		if replacement.start < end {
			// Duplicate spans are already emitted; contained wikilink updates
			// are included in the original Markdown label composition above.
			continue
		}
		result.WriteString(line[end:replacement.start])
		result.WriteString(replacement.text)
		end = replacement.end
	}
	result.WriteString(line[end:])
	return result.String()
}

func bodyLinkReplacement(re rewriteEntry, original string) string {
	if re.linkType == LinkTypeWikilink && strings.HasPrefix(re.newRawLink, "[[") {
		aliasStart := strings.IndexByte(re.rawLink, '|')
		if aliasStart >= 0 {
			if prefix, ok := strings.CutSuffix(re.newRawLink, re.rawLink[aliasStart:]); ok {
				return prefix + original[aliasStart:]
			}
		}
	}
	return re.newRawLink
}

func bodyLinkSpans(line, old string, linkType LinkType) []bodyLinkSpan {
	clean := stripParagraphCode(line)
	var spans []bodyLinkSpan
	if linkType == LinkTypeMarkdown {
		clean = maskParagraphWikiLinks(clean)
		boundaries := scanMarkdownBoundaries(clean, 1)
		for _, span := range markdownSpans(line, clean, nil, boundaries) {
			if line[span.start:span.end] == old {
				spans = append(spans, bodyLinkSpan{span.start, span.end})
			}
		}
		return spans
	}
	offset := 0
	for line := range strings.SplitSeq(clean, "\n") {
		for _, span := range wikiLinkSpans(line) {
			if span.raw == old {
				spans = append(spans, bodyLinkSpan{offset + span.start, offset + span.end})
			}
		}
		offset += len(line) + 1
	}
	return spans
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
	path    string
	cause   error
	partial bool
}

func (e *forwardRewriteConflict) Error() string {
	message := fmt.Sprintf("file changed before rewrite: %s", e.path)
	if e.cause != nil {
		message = fmt.Sprintf("could not reread file before rewrite: %s: %v", e.path, e.cause)
	}
	if e.partial {
		message += ". Earlier writes were kept"
	}
	return message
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
	conflict := &forwardRewriteConflict{path: fullPath, cause: err, partial: len(written) > 0}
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
	if !bytes.Equal(current, backup.writtenContent) {
		return &rollbackContentConflict{}
	}
	return rollbackWriteFile(fullPath, backup.content, backup.perm)
}

func restoreBackupFiles(vaultPath string, backups []rewriteBackup) []rollbackFailure {
	diskPaths := newVaultDiskPathResolver(vaultPath)
	var failures []rollbackFailure
	for i := len(backups) - 1; i >= 0; i-- {
		fb := backups[i]
		fullPath := fb.fullPath
		var err error
		if fullPath == "" {
			fullPath, err = diskPaths.existingPath(fb.path)
			if err != nil {
				err = &rollbackContentConflict{cause: err}
			}
		}
		if err == nil {
			err = writeRollbackContent(vaultPath, fullPath, fb)
		}
		if err == nil {
			err = os.Chtimes(fullPath, time.Time{}, fb.mtime)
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
			return nil, fmt.Errorf("cannot preserve wikilink destination while rewriting %q", re.rawLink)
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
		prepared = append(prepared, preparedFileRewrite{vaultPath: vaultPath, path: sourcePath, fullPath: fullPath, original: content, candidate: candidate, info: info, entries: entries})
	}
	return prepared, nil
}

// rewriteContentCandidate also updates planned Markdown raw links when their
// original labels contain independently rewritten wikilinks.
func rewriteContentCandidate(content []byte, rewrites []rewriteEntry) ([]byte, error) {
	for _, re := range rewrites {
		if re.newRawLink == "" {
			return nil, fmt.Errorf("cannot preserve wikilink destination while rewriting %q", re.rawLink)
		}
	}
	candidate, err := rewriteFrontmatterCandidate(content, rewrites)
	if err != nil {
		return nil, err
	}
	text := string(candidate)
	lines := strings.Split(text, "\n")
	lineOffsets := make([]int, len(lines))
	for i := 1; i < len(lines); i++ {
		lineOffsets[i] = lineOffsets[i-1] + len(lines[i-1]) + 1
	}
	var result strings.Builder
	end := 0
	// Use the parser's body boundaries before pairing any delimiters. Full
	// document pairing could let unmatched prose or frontmatter own a link
	// that the index correctly recognizes in a separate paragraph.
	walkBodyParagraphs(lines, frontmatterEnd(lines), func(lineNum int, raw, _ string) {
		var entries []rewriteEntry
		var indexes []int
		lastLine := lineNum + strings.Count(raw, "\n")
		for i, re := range rewrites {
			if re.linkType != LinkTypeFrontmatterWikilink && re.lineStart >= lineNum && re.lineStart <= lastLine {
				re.lineStart -= lineNum - 1
				entries = append(entries, re)
				indexes = append(indexes, i)
			}
		}
		start := lineOffsets[lineNum-1]
		result.WriteString(text[end:start])
		result.WriteString(replaceBodyLinks(raw, entries))
		end = start + len(raw)
		for i, index := range indexes {
			rewrites[index].newRawLink = entries[i].newRawLink
		}
	})
	result.WriteString(text[end:])
	candidate = []byte(result.String())
	return candidate, nil
}

func applyPreparedFileRewrites(prepared []preparedFileRewrite) (map[int64]int64, []rewriteBackup, []rollbackFailure, error) {
	newMtimes := make(map[int64]int64)
	for _, file := range prepared {
		if err := validateVaultWritePath(file.vaultPath, file.fullPath); err != nil {
			return nil, nil, nil, err
		}
	}

	var written []rewriteBackup
	for _, file := range prepared {
		current, info, err := checkRewriteContent(file.fullPath, file.original, file.info, written)
		if err != nil {
			return nil, nil, nil, err
		}
		backup := rewriteBackup{path: file.path, fullPath: file.fullPath, content: current, perm: file.info.Mode().Perm(), mtime: file.info.ModTime(), writtenInfo: info, writtenContent: file.candidate}
		written = append(written, backup)
		if err := rewriteWriteFile(file.fullPath, file.candidate, backup.perm); err != nil {
			return nil, nil, restoreBackupFiles(file.vaultPath, written), err
		}

		// Collect new mtime.
		info, err = os.Stat(file.fullPath)
		if err != nil {
			return nil, nil, restoreBackupFiles(file.vaultPath, written), err
		}
		sourceID := file.entries[0].sourceID
		newMtimes[sourceID] = info.ModTime().Unix()
	}

	return newMtimes, written, nil, nil
}

// isBasenameRawLink checks if a raw_link represents a basename link (no path separators).
func isBasenameRawLink(rawLink string, linkType LinkType, table ...bool) bool {
	switch linkType {
	case LinkTypeWikilink, LinkTypeFrontmatterWikilink:
		// raw_link is like "[[Target]]" or "[[Target|alias]]" or "[[Target#heading]]"
		inner := splitWikilinkParts(rawLink, table...).target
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
