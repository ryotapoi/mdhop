package core

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ryotapoi/mdhop/internal/resolution"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"gopkg.in/yaml.v3"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type SetValue interface {
	setValue()
}

type SetScalar string

func (SetScalar) setValue() {}

type SetSequence []string

func (SetSequence) setValue() {}

type SetOptions struct {
	File  string
	Key   string
	Value SetValue
}

type setMutationArguments struct {
	File  string
	Key   string
	Value string
	List  []string
}

func (o SetOptions) mutationArguments() setMutationArguments {
	args := setMutationArguments{File: o.File, Key: o.Key}
	switch value := o.Value.(type) {
	case SetScalar:
		args.Value = string(value)
	case SetSequence:
		args.List = []string(value)
		if args.List == nil {
			args.List = []string{}
		}
	}
	return args
}

type SetResult struct {
	File     string
	Key      string
	Value    SetValue
	Created  bool
	Changed  bool
	Warnings []MetaWarning
}

var setUpdate = prepareUpdate

const yamlMergeKey = "<<"

// Set rewrites one frontmatter key in a registered note and refreshes the
// index when the note changes.
func Set(vaultPath string, opts SetOptions, locations ...Locations) (*SetResult, error) {
	return withIndexMutation(vaultPath, selectedLocations(locations), opts.File, false,
		func(writer *IndexOperations) (*SetResult, error) { return writer.set(opts) })
}

func setTargetForLock(vaultPath, file string) disk.Path {
	normalized := vaultpath.Normalize(file).String()
	_, pathErr := resolution.VaultDestination(normalized)
	if file == "" || filepath.IsAbs(file) || pathErr != nil {
		return ""
	}
	_, target, err := resolveSetFile(vaultPath, normalized)
	if err != nil {
		return ""
	}
	return target
}

func resolveSetFile(vaultPath, file string) (logical, target disk.Path, err error) {
	logical, err = newVaultDiskPathResolver(vaultPath).writablePath(vaultpath.Normalize(file))
	if os.IsNotExist(err) {
		return "", "", fmt.Errorf("%w: %s", ErrFileNotFound, file)
	}
	if err != nil {
		return "", "", err
	}
	target, err = disk.EvalSymlinks(logical)
	return logical, target, err
}

func (m *IndexOperations) set(opts SetOptions) (*SetResult, error) {
	if err := m.session.Check(); err != nil {
		return nil, err
	}
	vaultPath, dbPath, locations := m.vaultPath, m.dbPath, m.locations
	file := vaultpath.Normalize(opts.File).String()
	_, pathErr := resolution.VaultDestination(file)
	if filepath.IsAbs(opts.File) || pathErr != nil {
		return nil, fmt.Errorf("%w: %s", ErrFileNotFound, opts.File)
	}

	db, err := openWriteIndexAt(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	rm, err := buildMapsFromDB(db)
	if err != nil {
		return nil, err
	}
	nodeID, ok := rm.pathToID[vaultpath.Normalize(file)]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrFileNotRegistered, opts.File)
	}

	indexedSignature, err := indexedFileSignature(db, nodeID)
	if err != nil {
		return nil, err
	}

	fullPath, target, err := resolveSetFile(vaultPath, file)
	if err != nil {
		return nil, err
	}
	var spelling string
	if rm.mode.UsesNearestBasename() {
		spelling, err = registeredPathSpelling(vaultPath, vaultpath.Normalize(file), fullPath)
		if err != nil {
			return nil, err
		}
	}
	original, info, err := mutation.ReadSetSource(target)
	if err != nil {
		return nil, err
	}
	if signatureOf(info) != indexedSignature {
		return nil, fmt.Errorf("%w: %s", ErrSourceStale, file)
	}
	if err := mutation.CheckSetTargetIdentity(fullPath, target, info); err != nil {
		return nil, err
	}
	if opts.Value == nil {
		opts.Value = SetScalar("")
	}
	newContent, created, err := rewriteFrontmatterValue(original, opts.Key, opts.Value)
	if err != nil {
		return nil, err
	}
	result := &SetResult{File: file, Key: opts.Key, Value: opts.Value, Created: created}
	if bytes.Equal(original, newContent) {
		snapshot := indexedRewriteSnapshot{info: info, content: original}
		path := vaultpath.Normalize(file)
		aliases, err := setIndexedAliases(vaultPath, rm, path, snapshot)
		if err != nil {
			return nil, err
		}
		result.Warnings, err = diagnoseUnchangedSet(vaultPath, rm, path, snapshot, aliases, m.loadConfig)
		if err != nil {
			return nil, err
		}
		if err := verifyUnchangedSet(fullPath, target, snapshot, aliases); err != nil {
			return nil, err
		}
		return result, nil
	}

	configPath := selectedLocations(locations).ConfigFile(vaultPath)
	replacement := mutation.NewSetReplacement(target)
	var updateResult UpdateResult
	plan := updateMutationPlan(func() (updateIndexWrite, error) {
		saved, info, err := mutation.ReadSetVersion(replacement.Target(), replacement.Published())
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(saved, newContent) || rm.mode.UsesNearestBasename() && signatureOf(info) != signatureOf(replacement.Published()) {
			return nil, mutation.NewForwardRewriteConflict(replacement.Target(), nil)
		}
		if configInfo, err := disk.Stat(configPath); err == nil && os.SameFile(info, configInfo) {
			if _, err := decodeConfig(saved, string(configPath)); err != nil {
				return nil, err
			}
			return nil, configChanged(configPath)
		}
		note := &updateNoteSnapshot{
			indexedRewriteSnapshot: indexedRewriteSnapshot{info: info, content: saved},
			path:                   file, fullPath: fullPath, spelling: spelling, loadConfig: m.loadConfig,
		}
		note.aliases, err = setIndexedAliases(vaultPath, rm, vaultpath.Normalize(file), note.indexedRewriteSnapshot)
		if err != nil {
			return nil, err
		}
		for _, alias := range note.aliases {
			replacement.RememberAlias(alias.fullPath)
		}
		return setUpdate(vaultPath, UpdateOptions{Files: []string{file}}, db, &updateResult, note, locations...)
	})
	plan.op, plan.args = "set", opts.mutationArguments()
	plan.rewrites = []mutation.Rewrite{{
		Path: vaultpath.Normalize(file), FullPath: fullPath, Original: original, Content: newContent, Info: info, Set: replacement,
	}}
	if err := executeMutation(m.session, db, plan); err != nil {
		return nil, err
	}

	result.Changed = true
	result.Warnings = updateResult.Warnings
	return result, nil
}

func setIndexedAliases(vaultPath string, rm *resolveMaps, path vaultpath.Path, snapshot indexedRewriteSnapshot) ([]sharedIndexedRewrite, error) {
	if !rm.mode.UsesNearestBasename() {
		return nil, nil
	}
	return indexedRewriteAliases(newReadVaultDiskPathResolver(vaultPath), rm, map[vaultpath.Path]indexedRewriteSnapshot{path: snapshot})
}

func diagnoseUnchangedSet(vaultPath string, rm *resolveMaps, path vaultpath.Path, snapshot indexedRewriteSnapshot, aliases []sharedIndexedRewrite, loadConfig func() (Config, error)) ([]MetaWarning, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, err
	}
	content := string(snapshot.content)
	var warnings []MetaWarning
	diagnose := func(path vaultpath.Path) error {
		parsed, err := parseValidatedIndexNote(path, content, cfg.Meta, rm)
		if err != nil {
			return err
		}
		for _, entry := range parsed.Meta {
			_, _, warning := normalizeMetaEntry(path.String(), entry, cfg.Meta)
			if warning != "" {
				warnings = append(warnings, MetaWarning{Path: path.String(), Text: warning})
			}
		}
		return nil
	}
	if err := diagnose(path); err != nil {
		return nil, err
	}
	for _, alias := range aliases {
		if !alias.isAsset {
			if err := diagnose(alias.path); err != nil {
				return nil, err
			}
		}
	}
	return warnings, nil
}

func verifyUnchangedSet(logical, target disk.Path, snapshot indexedRewriteSnapshot, aliases []sharedIndexedRewrite) error {
	content, info, err := mutation.ReadSetVersion(target, snapshot.info)
	if err != nil {
		return err
	}
	if signatureOf(info) != signatureOf(snapshot.info) || !bytes.Equal(content, snapshot.content) {
		return mutation.NewForwardRewriteConflict(target, nil)
	}
	if err := mutation.ProbeSetLinkCount(target); err != nil {
		return err
	}
	for _, alias := range aliases {
		if err := mutation.CheckSetTargetIdentity(alias.fullPath, target, snapshot.info); err != nil {
			return err
		}
	}
	if err := mutation.CheckSetTargetIdentity(logical, target, snapshot.info); err != nil {
		return err
	}
	return mutation.CheckSetTarget(target, snapshot.info, sameFileVersion)
}

func rewriteFrontmatterValue(content []byte, key string, value SetValue) ([]byte, bool, error) {
	lines := strings.Split(string(content), "\n")
	end := linkparse.FrontmatterEnd(lines)
	doc := &yaml.Node{}
	if end >= 0 {
		var err error
		doc, err = decodeSetFrontmatterDocument(lines[:end+1])
		if err != nil {
			return nil, false, fmt.Errorf("invalid frontmatter source: %w", err)
		}
	}

	candidate, created, err := editFrontmatterValue(lines, end, doc, key, value)
	if err != nil {
		return nil, false, err
	}
	var original *yaml.Node
	if len(doc.Content) > 0 {
		original = doc.Content[0]
	}
	if err := validateSetFrontmatter(original, candidate, key, value); err != nil {
		return nil, false, err
	}
	return candidate, created, nil
}

func decodeSetFrontmatterDocument(lines []string) (*yaml.Node, error) {
	decoder := yaml.NewDecoder(strings.NewReader(strings.Join(lines[1:len(lines)-1], "\n")))
	var doc yaml.Node
	if err := decoder.Decode(&doc); err != nil {
		if err == io.EOF {
			return &doc, nil
		}
		return nil, err
	}
	if err := decoder.Decode(new(yaml.Node)); err != io.EOF {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("frontmatter must contain a single YAML document")
	}
	return &doc, nil
}

func editFrontmatterValue(lines []string, end int, doc *yaml.Node, key string, value SetValue) ([]byte, bool, error) {
	_, sequence := value.(SetSequence)
	newLines := formatSetYAMLLines(key, value)
	if end < 0 {
		newLines := append([]string{"---"}, newLines...)
		newLines = append(newLines, "---")
		newLines = append(newLines, lines...)
		return []byte(strings.Join(newLines, "\n")), true, nil
	}

	if len(doc.Content) > 0 && doc.Content[0].Anchor != "" {
		return nil, false, fmt.Errorf("frontmatter has unsupported anchor on root; set cannot preserve shared values")
	}
	// Empty frontmatter (e.g. "---\n---\n") has no YAML document.
	// Treat it the same as "key not present": append a new mapping entry.
	if len(doc.Content) == 0 {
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
		if isSetYAMLMergeKey(keyNode) {
			return nil, false, diagnostic.Errorf("frontmatter key %q conflicts with a YAML merge key", key)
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
		case sequence && valNode.Kind != yaml.SequenceNode:
			return nil, false, diagnostic.Errorf("frontmatter key %q has unsupported value; set supports scalar or sequence values for list writes", key)
		case !sequence && valNode.Kind == yaml.SequenceNode:
			return nil, false, diagnostic.Errorf("frontmatter key %q has sequence value; set supports scalar values only", key)
		case !sequence:
			return nil, false, diagnostic.Errorf("frontmatter key %q has unsupported value; set supports single-line scalar values only", key)
		}
		if mapping.Style&yaml.FlowStyle != 0 {
			return rewriteSetFlowMapping(lines, end, mapping, matchIndex, newLines)
		}
		if sequence {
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
		return rewriteSetFlowMapping(lines, end, mapping, -1, newLines)
	}
	lines = append(lines[:end], append(newLines, lines[end:]...)...)
	return []byte(strings.Join(lines, "\n")), true, nil
}

func validateSetFrontmatter(original *yaml.Node, content []byte, key string, value SetValue) error {
	lines := strings.Split(string(content), "\n")
	end := linkparse.FrontmatterEnd(lines)
	if end < 0 {
		return fmt.Errorf("set candidate has no frontmatter")
	}
	doc, err := decodeSetFrontmatterDocument(lines[:end+1])
	if err != nil {
		return fmt.Errorf("set candidate has invalid frontmatter: %w", err)
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("set candidate frontmatter must be a mapping")
	}

	target, otherEntries := setFrontmatterEntries(doc.Content[0], key)
	if !matchesSetValue(target, value) {
		return diagnostic.Errorf("set candidate does not decode frontmatter key %q to the requested value", key)
	}
	_, originalEntries := setFrontmatterEntries(original, key)
	if !slices.EqualFunc(originalEntries, otherEntries, func(left, right *yaml.Node) bool {
		return sameFrontmatterMeaning(left, right, nil)
	}) {
		return diagnostic.Errorf("set candidate changes frontmatter entries other than %q", key)
	}
	return nil
}

func setFrontmatterEntries(mapping *yaml.Node, key string) (target *yaml.Node, other []*yaml.Node) {
	if mapping == nil {
		return nil, nil
	}
	for i := 0; i < len(mapping.Content); i += 2 {
		name, val := mapping.Content[i], mapping.Content[i+1]
		if name.Kind == yaml.ScalarNode && name.Value == key && (key != yamlMergeKey || name.ShortTag() == "!!str") {
			if target != nil {
				return nil, nil
			}
			target = val
		} else {
			other = append(other, name, val)
		}
	}
	return target, other
}

func isSetYAMLMergeKey(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.Value == yamlMergeKey && node.ShortTag() == "!!merge"
}

func matchesSetValue(node *yaml.Node, value SetValue) bool {
	if node == nil {
		return false
	}
	switch value := value.(type) {
	case SetScalar:
		return node.Kind == yaml.ScalarNode && node.Value == string(value)
	case SetSequence:
		return node.Kind == yaml.SequenceNode && slices.EqualFunc(node.Content, value, func(item *yaml.Node, want string) bool {
			return item.Kind == yaml.ScalarNode && item.Tag == "!!str" && item.Value == want
		})
	}
	return false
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

func rewriteSetFlowMapping(lines []string, end int, mapping *yaml.Node, matchIndex int, newLines []string) ([]byte, bool, error) {
	var replacement yaml.Node
	if err := yaml.Unmarshal([]byte(strings.Join(newLines, "\n")), &replacement); err != nil {
		return nil, false, err
	}
	entry := replacement.Content[0].Content
	created := matchIndex < 0
	container := yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle, Content: entry}
	if !created {
		container.Kind = yaml.SequenceNode
		container.Content = entry[1:]
	}
	encoded, err := yaml.Marshal(&container)
	if err != nil {
		return nil, false, err
	}
	flow := strings.TrimSuffix(string(encoded), "\n")
	edit := flow[1 : len(flow)-1]

	yamlLines := linkparse.SplitFrontmatterYAMLLines(lines[:end+1])
	source := strings.Join(lines[:end], "\n")
	yamlStart := len(lines[0]) + 1
	var start, stop int
	if created {
		start, err = setFlowMappingClose(source, yamlLines, yamlStart, mapping)
		if err != nil {
			return nil, false, err
		}
		stop = start
		if len(mapping.Content) > 0 {
			var doc yaml.Node
			if err := yaml.Unmarshal([]byte(source[yamlStart:start]+",}"), &doc); err == nil {
				edit = ", " + edit
			} else if source[start-1] == ',' {
				edit = " " + edit
			}
		}
	} else {
		old := mapping.Content[matchIndex+1]
		start, err = setFlowNodeOffset(yamlLines, old)
		if err != nil {
			return nil, false, err
		}
		if old.Kind == yaml.ScalarNode && old.Value == "" && (source[start] == ',' || source[start] == '}') {
			start = len(strings.TrimRightFunc(source[:start], setYAMLFlowSpace))
			if source[start-1] == ':' && setFlowEmptyValueUsesSeparator(source[yamlStart:start], source[start:], edit, mapping, matchIndex) {
				edit = " " + edit
			} else {
				edit = ": " + edit
			}
			stop = start
		} else {
			root, err := setFlowNodeOffset(yamlLines, mapping)
			if err != nil {
				return nil, false, err
			}
			stop, err = setFlowValueEnd(source, yamlLines, source[yamlStart:root], start, old)
			if err != nil {
				return nil, false, err
			}
			if source[start-1] == ':' {
				edit = " " + edit
			}
			if source[stop] == '#' {
				edit += " "
			}
		}
	}
	return []byte(source[:start] + edit + source[stop:] + "\n" + strings.Join(lines[end:], "\n")), created, nil
}

func setFlowEmptyValueUsesSeparator(before, after, value string, original *yaml.Node, matchIndex int) bool {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(before+" "+value+after), &doc); err != nil {
		return false
	}
	entries := doc.Content[0].Content
	return len(entries) == len(original.Content) && sameFrontmatterMeaning(original.Content[matchIndex], entries[matchIndex], nil)
}

func setFlowMappingClose(source string, lines frontmatterSource, yamlStart int, mapping *yaml.Node) (int, error) {
	search, err := setFlowNodeOffset(lines, lastSetFlowNode(mapping))
	if err != nil {
		return 0, err
	}
	for {
		offset := strings.IndexByte(source[search:], '}')
		if offset < 0 {
			return 0, fmt.Errorf("cannot locate end of frontmatter flow mapping")
		}
		close := search + offset
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(source[yamlStart:close+1]), &doc); err == nil {
			return close, nil
		}
		search = close + 1
	}
}

func setFlowNodeOffset(lines frontmatterSource, node *yaml.Node) (int, error) {
	if node.Line >= 1 && node.Line <= len(lines) {
		line := lines[node.Line-1]
		if offset, ok := linkparse.UTF8ColumnOffset(line.Text, node.Column); ok {
			return line.ByteOffset + offset, nil
		}
	}
	return 0, fmt.Errorf("frontmatter flow node position is out of range")
}

// yaml.Node exposes only the token start. Keep flow delimiters in the probe:
// yaml.v3 can include a colon in a plain scalar before ',' or '}', and would
// end the scalar before that same colon if it were followed by a line break.
func setFlowValueEnd(source string, lines frontmatterSource, header string, start int, node *yaml.Node) (int, error) {
	search, err := setFlowNodeOffset(lines, lastSetFlowNode(node))
	if err != nil {
		return 0, err
	}
	for {
		offset := strings.IndexAny(source[search:], ",}#")
		if offset < 0 {
			break
		}
		delimiter := search + offset
		fragment := source[start:delimiter]
		suffix := "\n}"
		switch source[delimiter] {
		case ',':
			suffix = ",}"
		case '}':
			suffix = "}"
		}
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(header+"{_: "+fragment+suffix), &doc); err == nil {
			entries := doc.Content[0].Content
			if len(entries) == 2 && sameFrontmatterMeaning(node, entries[1], nil) {
				return start + len(strings.TrimRightFunc(fragment, setYAMLFlowSpace)), nil
			}
		}
		search = delimiter + 1
	}
	return 0, fmt.Errorf("cannot locate end of frontmatter flow node")
}

func lastSetFlowNode(node *yaml.Node) *yaml.Node {
	for len(node.Content) > 0 {
		node = node.Content[len(node.Content)-1]
	}
	return node
}

func setYAMLFlowSpace(r rune) bool {
	return r == ' ' || r == '\t' || linkparse.IsYAMLBlockLineBreak(r)
}

func formatSetYAMLLines(key string, value SetValue) []string {
	if key == yamlMergeKey {
		key = strconv.Quote(key)
	} else {
		key = formatSetYAMLValue(key)
	}
	switch value := value.(type) {
	case SetScalar:
		return []string{key + ": " + formatSetYAMLValue(string(value))}
	case SetSequence:
		if len(value) == 0 {
			return []string{key + ": []"}
		}
		lines := []string{key + ":"}
		for _, item := range value {
			lines = append(lines, "  - "+strconv.Quote(item))
		}
		return lines
	}
	return nil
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
// collection after its opening "[" / "{" or a ",". A leading tag is part of
// the scalar prefix. A quote inside a plain scalar such as "don't" is ordinary.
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
		case ch == '!' && atScalarStart:
			tagEnd := strings.IndexAny(line[i:], " \t")
			if tagEnd < 0 {
				return -1
			}
			i += tagEnd - 1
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
