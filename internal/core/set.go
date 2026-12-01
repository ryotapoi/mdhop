package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"gopkg.in/yaml.v3"
)

// SetOptions controls a single frontmatter key/value write.
type SetOptions struct {
	File  string // vault-relative path
	Key   string
	Value string
	List  []string // non-nil writes a YAML sequence
}

// SetResult reports the outcome of the set operation.
type SetResult struct {
	File     string
	Key      string
	Value    string
	List     []string
	Created  bool
	Warnings []MetaWarning
}

var setUpdate = update
var setChtimes = os.Chtimes

// Set rewrites one frontmatter key in a registered note and refreshes
// the index entry for that note.
func Set(vaultPath string, opts SetOptions, locations ...Locations) (*SetResult, error) {
	mutation, err := BeginIndexMutation(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer mutation.Close()
	return mutation.Set(opts)
}

// Set runs the operation while the mutation holds the selected index lock.
func (m *IndexMutation) Set(opts SetOptions) (result *SetResult, resultErr error) {
	vaultPath, dbPath, locations := m.vaultPath, m.dbPath, m.locations
	file := NormalizePath(opts.File)
	if filepath.IsAbs(opts.File) || pathEscapesVault(file) {
		return nil, fmt.Errorf("%w: %s", ErrFileNotFound, opts.File)
	}

	db, err := openDBCheckedAt(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	rm, err := buildMapsFromDB(db)
	if err != nil {
		return nil, err
	}
	nodeID, ok := rm.pathToID[file]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrFileNotRegistered, opts.File)
	}

	var dbMtime int64
	if err := db.QueryRow("SELECT mtime FROM nodes WHERE id = ?", nodeID).Scan(&dbMtime); err != nil {
		return nil, err
	}

	diskPaths := newVaultDiskPathResolver(vaultPath)
	fullPath, err := diskPaths.writablePath(file)
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("%w: %s", ErrFileNotFound, file)
	}
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		return nil, err
	}
	if info.ModTime().Unix() != dbMtime {
		return nil, fmt.Errorf("%w: %s", ErrSourceStale, file)
	}

	original, err := os.ReadFile(fullPath)
	if err != nil {
		return nil, err
	}
	newContent, created, err := rewriteFrontmatterValue(original, opts.Key, opts.Value, opts.List)
	if err != nil {
		return nil, err
	}

	backup := rewriteBackup{
		path:           file,
		fullPath:       fullPath,
		content:        original,
		perm:           info.Mode().Perm(),
		mtime:          info.ModTime(),
		writtenContent: newContent,
	}
	record, err := startMutationRecord(dbPath, "set", opts, []string{file})
	if err != nil {
		return nil, err
	}
	defer func() { finishMutationRecord(record, result != nil, &resultErr) }()

	if _, _, err := checkRewriteContent(fullPath, original, nil, nil); err != nil {
		return nil, err
	}
	if err := writeFilePreservePerm(fullPath, newContent, backup.perm); err != nil {
		return nil, wrapRollbackFailures(err, restoreSetBackup(vaultPath, backup))
	}

	updateResult, err := setUpdate(vaultPath, UpdateOptions{Files: []string{file}}, db, locations...)
	if err != nil {
		return nil, wrapRollbackFailures(err, restoreSetBackup(vaultPath, backup))
	}

	return &SetResult{
		File:     file,
		Key:      opts.Key,
		Value:    opts.Value,
		List:     opts.List,
		Created:  created,
		Warnings: updateResult.Warnings,
	}, nil
}

func restoreSetBackup(vaultPath string, backup rewriteBackup) []rollbackFailure {
	var failures []rollbackFailure
	if err := writeRollbackContent(vaultPath, backup.fullPath, backup); err != nil {
		failures = append(failures, rollbackFailure{action: "restore", path: backup.path, err: err})
		if _, conflict := err.(*rollbackContentConflict); conflict {
			return failures
		}
	}
	if err := setChtimes(backup.fullPath, backup.mtime, backup.mtime); err != nil {
		failures = append(failures, rollbackFailure{action: "restore modification time for", path: backup.path, err: err})
	}
	return failures
}

func rewriteFrontmatterValue(content []byte, key, value string, list []string) ([]byte, bool, error) {
	text := string(content)
	lines := strings.Split(text, "\n")
	end := frontmatterEnd(lines)
	newLines := formatSetYAMLLines(key, value, list)
	if end < 0 {
		newLines := append([]string{"---"}, newLines...)
		newLines = append(newLines, "---")
		newLines = append(newLines, lines...)
		return []byte(strings.Join(newLines, "\n")), true, nil
	}

	yamlContent := strings.Join(lines[1:end], "\n")
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(yamlContent), &doc); err != nil {
		return nil, false, err
	}
	if len(doc.Content) > 0 && doc.Content[0].Anchor != "" {
		return nil, false, fmt.Errorf("frontmatter has unsupported anchor on root; set cannot preserve shared values")
	}
	// Empty frontmatter (e.g. "---\n---\n") unmarshals to a zero-value Node
	// (doc.Kind == 0, not yaml.DocumentNode) rather than an empty mapping.
	// Treat it the same as "key not present": append a new mapping entry.
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind == 0 ||
		(doc.Content[0].Kind == yaml.ScalarNode && doc.Content[0].Tag == "!!null") {
		lines = append(lines[:end], append(newLines, lines[end:]...)...)
		return []byte(strings.Join(lines, "\n")), true, nil
	}
	if doc.Content[0].Kind != yaml.MappingNode {
		return nil, false, fmt.Errorf("frontmatter must be a mapping")
	}
	mapping := doc.Content[0]
	matchIndex := -1
	matchCount := 0
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		keyNode := mapping.Content[i]
		if keyNode.Kind == yaml.AliasNode {
			return nil, false, fmt.Errorf("frontmatter has unsupported alias key; set cannot identify a single key")
		}
		if keyNode.Value != key {
			continue
		}
		matchIndex = i
		matchCount++
	}
	if matchCount > 1 {
		return nil, false, diagnostic.Errorf("frontmatter has duplicate key %q", key)
	}
	if matchIndex >= 0 {
		valNode := mapping.Content[matchIndex+1]
		if setNodeHasAnchorOrAlias(mapping.Content[matchIndex]) || setNodeHasAnchorOrAlias(valNode) {
			return nil, false, diagnostic.Errorf("frontmatter key %q has unsupported anchor or alias; set cannot preserve shared values", key)
		}
		switch {
		case valNode.Kind == yaml.ScalarNode:
			if valNode.Style == yaml.LiteralStyle || valNode.Style == yaml.FoldedStyle {
				return nil, false, diagnostic.Errorf("frontmatter key %q has unsupported value; set supports single-line scalar values only", key)
			}
			if frontmatterValueLineCount(mapping, matchIndex, end, lines) > 1 {
				return nil, false, diagnostic.Errorf("frontmatter key %q has multi-line value; set supports single-line scalar values only", key)
			}
		case list != nil && valNode.Kind != yaml.SequenceNode:
			return nil, false, diagnostic.Errorf("frontmatter key %q has unsupported value; set supports scalar or sequence values for list writes", key)
		case list == nil && valNode.Kind == yaml.SequenceNode:
			return nil, false, diagnostic.Errorf("frontmatter key %q has sequence value; set supports scalar values only", key)
		case list == nil:
			return nil, false, diagnostic.Errorf("frontmatter key %q has unsupported value; set supports single-line scalar values only", key)
		}
		if mapping.Style&yaml.FlowStyle != 0 {
			return rewriteSetFlowMapping(lines, end, &doc, matchIndex, newLines)
		}
		if list != nil {
			start := mapping.Content[matchIndex].Line
			stop := end
			if nextKeyIndex := matchIndex + 2; nextKeyIndex < len(mapping.Content) {
				stop = mapping.Content[nextKeyIndex].Line
			}
			stop, err := setListValueEnd(valNode, stop, lines)
			if err != nil {
				return nil, false, err
			}
			if start < 1 || start > stop || stop > len(lines) {
				return nil, false, diagnostic.Errorf("frontmatter key %q lines are out of range", key)
			}
			comment := yamlCommentSuffix(lines[start])
			if valNode.Kind == yaml.SequenceNode && valNode.Style&yaml.FlowStyle != 0 {
				if parsedComment := setFlowSequenceCommentSuffix(valNode, lines[start]); parsedComment != "" {
					comment = parsedComment
				}
			}
			newLines[0] += comment
			lines = append(lines[:start], append(newLines, lines[stop:]...)...)
			return []byte(strings.Join(lines, "\n")), false, nil
		}
		// yaml.Node.Line is 1-based against the YAML body. The opening "---"
		// is file line 1, so yaml line 1 = file line 2 and file line = Line + 1.
		fileLine := valNode.Line + 1
		if fileLine < 1 || fileLine > len(lines) {
			return nil, false, diagnostic.Errorf("frontmatter key %q line is out of range", key)
		}
		lines[fileLine-1] = newLines[0] + yamlCommentSuffix(lines[fileLine-1])
		return []byte(strings.Join(lines, "\n")), false, nil
	}

	if mapping.Style&yaml.FlowStyle != 0 {
		return rewriteSetFlowMapping(lines, end, &doc, -1, newLines)
	}
	lines = append(lines[:end], append(newLines, lines[end:]...)...)
	return []byte(strings.Join(lines, "\n")), true, nil
}

// Replacing an anchored node can remove a definition or change values reached
// by other keys. Inspect Content only: following Alias would traverse references
// outside the replacement and may encounter cycles.
func setNodeHasAnchorOrAlias(node *yaml.Node) bool {
	if node.Anchor != "" || node.Kind == yaml.AliasNode {
		return true
	}
	for _, child := range node.Content {
		if setNodeHasAnchorOrAlias(child) {
			return true
		}
	}
	return false
}

// Flow mappings may put several keys on one physical line, so replacing that
// line would remove unrelated entries. Re-encode only this frontmatter form.
func rewriteSetFlowMapping(lines []string, end int, doc *yaml.Node, matchIndex int, newLines []string) ([]byte, bool, error) {
	var replacement yaml.Node
	if err := yaml.Unmarshal([]byte(strings.Join(newLines, "\n")), &replacement); err != nil {
		return nil, false, err
	}
	entry := replacement.Content[0].Content
	mapping := doc.Content[0]
	if matchIndex < 0 {
		mapping.Content = append(mapping.Content, entry...)
	} else {
		oldValue := mapping.Content[matchIndex+1]
		entry[1].HeadComment = oldValue.HeadComment
		entry[1].LineComment = oldValue.LineComment
		entry[1].FootComment = oldValue.FootComment
		mapping.Content[matchIndex+1] = entry[1]
	}
	yamlContent, err := yaml.Marshal(doc)
	if err != nil {
		return nil, false, err
	}
	rewritten := append([]string{lines[0]}, strings.Split(strings.TrimSuffix(string(yamlContent), "\n"), "\n")...)
	rewritten = append(rewritten, lines[end:]...)
	return []byte(strings.Join(rewritten, "\n")), matchIndex < 0, nil
}

func formatSetYAMLLines(key, value string, list []string) []string {
	key = formatSetYAMLValue(key)
	if list == nil {
		return []string{key + ": " + formatSetYAMLValue(value)}
	}
	if len(list) == 0 {
		return []string{key + ": []"}
	}
	lines := []string{key + ":"}
	for _, item := range list {
		lines = append(lines, "  - "+strconv.Quote(item))
	}
	return lines
}

// setListValueEnd ends the replacement immediately after the parsed value,
// preserving comments and formatting before the next key or frontmatter end.
func setListValueEnd(value *yaml.Node, stop int, lines []string) (int, error) {
	lastLine := value.Line
	if value.Kind == yaml.SequenceNode && value.Style&yaml.FlowStyle != 0 {
		var err error
		lastLine, err = setFlowSequenceEnd(value, stop, lines)
		if err != nil {
			return 0, err
		}
	} else {
		for _, child := range value.Content {
			childEnd, err := setListValueEnd(child, 0, lines)
			if err != nil {
				return 0, err
			}
			lastLine = max(lastLine, childEnd)
		}
		lastLine = max(lastLine, setScalarValueEnd(value, lines))
	}
	if stop == 0 {
		return lastLine, nil
	}
	return min(stop, lastLine+1), nil
}

// setScalarValueEnd finds the last physical line of block and quoted scalar
// sequence items. yaml.Node records their starting line, but not their end.
func setScalarValueEnd(value *yaml.Node, lines []string) int {
	if value.Kind != yaml.ScalarNode || value.Line < 0 || value.Line >= len(lines) {
		return value.Line
	}
	switch value.Style {
	case yaml.LiteralStyle, yaml.FoldedStyle:
		return setIndentedValueEnd(value.Line, lines)
	case yaml.DoubleQuotedStyle:
		return setQuotedScalarEnd(value.Line, value.Column, lines, '"')
	case yaml.SingleQuotedStyle:
		return setQuotedScalarEnd(value.Line, value.Column, lines, '\'')
	default:
		if isBlockSequenceItem(lines[value.Line]) {
			return setIndentedValueEnd(value.Line, lines)
		}
		return value.Line
	}
}

func isBlockSequenceItem(line string) bool {
	trimmed := strings.TrimLeft(line, " \t")
	return trimmed == "-" || strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "-\t")
}

// setIndentedValueEnd returns the last non-blank line indented deeper than
// start, which is where block scalars and plain sequence items end.
func setIndentedValueEnd(start int, lines []string) int {
	indent := leadingIndent(lines[start])
	end := start
	for line := start + 1; line < len(lines); line++ {
		if strings.TrimSpace(lines[line]) == "" {
			continue
		}
		if leadingIndent(lines[line]) <= indent {
			break
		}
		end = line
	}
	return end
}

// Let the same parser that accepted the original value determine which line
// completes it. Quotes inside plain scalars and brackets inside quoted values
// must not be interpreted by a separate YAML scanner.
func setFlowSequenceEnd(value *yaml.Node, stop int, lines []string) (int, error) {
	if stop == 0 {
		stop = len(lines)
	}
	firstLine := string([]rune(lines[value.Line])[value.Column-1:])
	for line := value.Line; line < stop; line++ {
		if !strings.Contains(lines[line], "]") {
			continue
		}
		fragment := firstLine
		if line > value.Line {
			fragment += "\n" + strings.Join(lines[value.Line+1:line+1], "\n")
		}
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(fragment), &doc); err == nil &&
			len(doc.Content) == 1 && doc.Content[0].Kind == yaml.SequenceNode {
			return line, nil
		}
	}
	return 0, fmt.Errorf("cannot locate end of frontmatter flow sequence")
}

// Flow comments may belong to an item rather than the sequence itself. Use
// parsed comments to avoid treating quotes within plain items as delimiters.
func setFlowSequenceCommentSuffix(value *yaml.Node, line string) string {
	for _, comments := range []string{value.HeadComment, value.LineComment, value.FootComment} {
		for _, comment := range strings.Split(comments, "\n") {
			if comment == "" || !strings.HasSuffix(line, comment) {
				continue
			}
			start := len(line) - len(comment)
			if start > 0 && (line[start-1] == ' ' || line[start-1] == '\t') {
				return line[start-1:]
			}
		}
	}
	for _, child := range value.Content {
		if suffix := setFlowSequenceCommentSuffix(child, line); suffix != "" {
			return suffix
		}
	}
	return ""
}

func setQuotedScalarEnd(start, column int, lines []string, quote byte) int {
	opened := false
	for line := start; line < len(lines); line++ {
		startColumn := 0
		if line == start && column > 1 {
			startColumn = len(string([]rune(lines[line])[:column-1]))
		}
		for column := startColumn; column < len(lines[line]); column++ {
			if lines[line][column] != quote {
				continue
			}
			if quote == '"' && yamlQuoteEscaped(lines[line], column) {
				continue
			}
			if quote == '\'' && opened && column+1 < len(lines[line]) && lines[line][column+1] == quote {
				column++
				continue
			}
			if opened {
				return line
			}
			opened = true
		}
	}
	return start
}

func yamlQuoteEscaped(line string, quoteIndex int) bool {
	backslashes := 0
	for index := quoteIndex - 1; index >= 0 && line[index] == '\\'; index-- {
		backslashes++
	}
	return backslashes%2 == 1
}

func leadingIndent(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

func frontmatterValueLineCount(mapping *yaml.Node, keyIndex, frontmatterEndLine int, lines []string) int {
	valNode := mapping.Content[keyIndex+1]
	if setScalarValueEnd(valNode, lines) > valNode.Line || mapping.Content[keyIndex].Line != valNode.Line {
		return 2
	}
	stop := frontmatterEndLine
	stopColumn := 0
	if nextKeyIndex := keyIndex + 2; nextKeyIndex < len(mapping.Content) {
		stop = mapping.Content[nextKeyIndex].Line
		if mapping.Style&yaml.FlowStyle != 0 && stop > valNode.Line {
			stopColumn = mapping.Content[nextKeyIndex].Column
			stop++
		}
	}
	count := 1
	for lineIndex := valNode.Line + 1; lineIndex < stop && lineIndex < len(lines); lineIndex++ {
		line := lines[lineIndex]
		if stopColumn > 0 && lineIndex == stop-1 {
			line = string([]rune(line)[:stopColumn-1])
		}
		line = strings.TrimSpace(stripYAMLComment(line))
		if mapping.Style&yaml.FlowStyle != 0 {
			line = strings.TrimSpace(strings.Trim(line, ",}"))
		}
		if line == "" {
			continue
		}
		count++
	}
	return count
}

func formatSetYAMLValue(value string) string {
	if needsSetYAMLQuotes(value) {
		return strconv.Quote(value)
	}
	return value
}

// yamlPlainScalarIndicators are characters that, per the YAML plain-scalar
// grammar, cannot start a plain (unquoted) scalar without changing its
// meaning (block sequence entry, anchor, tag, flow collection, etc.).
// Without this check, a value like "- leading dash" is written verbatim and
// reparses as a YAML block sequence entry, corrupting the frontmatter block
// for every key that follows it.
const yamlPlainScalarIndicators = "-?:,[]{}#&*!|>'\"%@`"

func needsSetYAMLQuotes(value string) bool {
	if value == "" || strings.TrimSpace(value) != value {
		return true
	}
	lower := strings.ToLower(value)
	switch lower {
	case "true", "false", "null", "~", ".nan", ".inf", "-.inf", "+.inf":
		return true
	}
	if _, err := strconv.ParseFloat(value, 64); err == nil {
		return true
	}
	if strings.ContainsAny(value, "\n\r\t") {
		return true
	}
	if strings.Contains(value, ": ") || strings.HasSuffix(value, ":") {
		return true
	}
	if strings.Contains(value, " #") {
		return true
	}
	if strings.ContainsRune(yamlPlainScalarIndicators, rune(value[0])) {
		return true
	}
	return false
}

// yamlCommentSuffix returns the comment of line including the whitespace
// before '#', or "" when line has no comment.
func yamlCommentSuffix(line string) string {
	i := yamlCommentStart(line)
	if i < 0 {
		return ""
	}
	if i == 0 {
		return line
	}
	return line[i-1:]
}

// stripYAMLComment returns line with the YAML comment portion removed.
func stripYAMLComment(line string) string {
	if i := yamlCommentStart(line); i >= 0 {
		return line[:i]
	}
	return line
}

// yamlCommentStart returns the index of the '#' that starts a comment, or -1.
// A '#' starts a comment only at the beginning of the line or after
// whitespace, and only outside single- or double-quoted scalars on the line.
// A quote opens a quoted scalar only where a scalar starts: at the first
// non-blank character of the line, after an unquoted ": ", or inside a flow
// collection after its opening "[" / "{" or a ",". A quote inside a plain
// scalar such as "don't" is an ordinary character.
func yamlCommentStart(line string) int {
	inSingle := false
	inDouble := false
	atScalarStart := true
	flowDepth := 0
	prev := byte(' ')
	for i := 0; i < len(line); i++ {
		ch := line[i]
		switch {
		case inDouble:
			if ch == '"' && !yamlQuoteEscaped(line, i) {
				inDouble = false
			}
		case inSingle:
			if ch == '\'' {
				if i+1 < len(line) && line[i+1] == '\'' {
					i++
				} else {
					inSingle = false
				}
			}
		case ch == ' ' || ch == '\t':
			if prev == ':' {
				atScalarStart = true
			}
		case ch == '#' && (prev == ' ' || prev == '\t'):
			return i
		case (ch == '[' || ch == '{') && (atScalarStart || flowDepth > 0):
			flowDepth++
			atScalarStart = true
		case ch == ',' && flowDepth > 0:
			atScalarStart = true
		case (ch == ']' || ch == '}') && flowDepth > 0:
			flowDepth--
			atScalarStart = false
		default:
			if atScalarStart {
				inDouble = ch == '"'
				inSingle = ch == '\''
			}
			atScalarStart = false
		}
		prev = line[i]
	}
	return -1
}
