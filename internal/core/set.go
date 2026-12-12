package core

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
	"gopkg.in/yaml.v3"
)

type SetOptions struct {
	File  string
	Key   string
	Value string
	List  []string // non-nil writes a YAML sequence
}

type SetResult struct {
	File     string
	Key      string
	Value    string
	List     []string
	Created  bool
	Changed  bool
	Warnings []MetaWarning
}

var setUpdate = prepareUpdate
var setChtimes = mutation.RestoreNoteTimes
var errSetHardlinked = errors.New("set cannot replace a file with multiple hard links")

const yamlMergeKey = "<<"

// Set rewrites one frontmatter key in a registered note and refreshes the
// index when the note changes.
func Set(vaultPath string, opts SetOptions, locations ...Locations) (*SetResult, error) {
	mutation, err := BeginSetWrite(vaultPath, opts.File, locations...)
	if err != nil {
		return nil, err
	}
	defer mutation.Close()
	return mutation.Set(opts)
}

// BeginSetWrite rejects a known hard-linked target before creating the index
// lock, then uses the shared writer acquisition. The caller must close the writer.
func BeginSetWrite(vaultPath, file string, locations ...Locations) (*IndexMutation, error) {
	policy := IndexWritePolicy{
		beforeLockCreate: func() error {
			target := setTargetForLock(vaultPath, file)
			if target != "" {
				if err := probeSetLinkCount(target); errors.Is(err, errSetHardlinked) {
					return err
				}
			}
			return nil
		},
	}
	writer, err := BeginIndexWrite(vaultPath, policy, locations...)
	if errors.Is(err, os.ErrPermission) {
		if dbPath, pathErr := resolveDBPath(vaultPath, locations...); pathErr == nil {
			err = colocatedSetPermissionError(dbPath, setTargetForLock(vaultPath, file), err)
		}
	}
	return writer, err
}

func setTargetForLock(vaultPath, file string) disk.Path {
	normalized := vaultpath.Normalize(file).String()
	if file == "" || filepath.IsAbs(file) || pathEscapesVault(normalized) {
		return ""
	}
	_, target, err := resolveSetFile(vaultPath, normalized)
	if err != nil {
		return ""
	}
	return target
}

func probeSetLinkCount(target disk.Path) error {
	info, err := disk.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return err
	}
	count, err := disk.PathLinkCount(target, info)
	if err != nil {
		return err
	}
	return rejectSetHardlinks(target, count)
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

// Set runs the operation while the mutation holds the selected index lock.
func (m *IndexMutation) Set(opts SetOptions) (*SetResult, error) {
	vaultPath, dbPath, locations := m.vaultPath, m.dbPath, m.locations
	file := vaultpath.Normalize(opts.File).String()
	if filepath.IsAbs(opts.File) || pathEscapesVault(file) {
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
	if rm.nearest != nil {
		spelling, err = registeredPathSpelling(vaultPath, vaultpath.Normalize(file), fullPath)
		if err != nil {
			return nil, err
		}
	}
	original, info, err := readSetSource(target)
	if err != nil {
		return nil, err
	}
	if signatureOf(info) != indexedSignature {
		return nil, fmt.Errorf("%w: %s", ErrSourceStale, file)
	}
	if err := checkSetTargetIdentity(fullPath, target, info); err != nil {
		return nil, err
	}
	newContent, created, err := rewriteFrontmatterValue(original, opts.Key, opts.Value, opts.List)
	if err != nil {
		return nil, err
	}
	result := &SetResult{File: file, Key: opts.Key, Value: opts.Value, List: opts.List, Created: created}
	if bytes.Equal(original, newContent) {
		snapshot := indexedRewriteSnapshot{info: info, content: original}
		path := vaultpath.Normalize(file)
		aliases, err := setIndexedAliases(vaultPath, rm, path, snapshot)
		if err != nil {
			return nil, err
		}
		result.Warnings, err = diagnoseUnchangedSet(vaultPath, rm, path, snapshot, aliases, locations...)
		if err != nil {
			return nil, err
		}
		if err := verifyUnchangedSet(fullPath, target, snapshot, aliases); err != nil {
			return nil, err
		}
		return result, nil
	}

	replacement := &setReplacement{target: target}
	var updateResult UpdateResult
	plan := updateMutationPlan(vaultPath, func() (updateIndexWrite, error) {
		saved, info, err := readSetVersion(replacement.target, replacement.published)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(saved, newContent) || rm.nearest != nil && signatureOf(info) != signatureOf(replacement.published) {
			return nil, &forwardRewriteConflict{path: string(replacement.target)}
		}
		note := &updateNoteSnapshot{
			indexedRewriteSnapshot: indexedRewriteSnapshot{info: info, content: saved},
			path:                   file, fullPath: fullPath, spelling: spelling,
		}
		note.aliases, err = setIndexedAliases(vaultPath, rm, vaultpath.Normalize(file), note.indexedRewriteSnapshot)
		if err != nil {
			return nil, err
		}
		for _, alias := range note.aliases {
			replacement.aliasPaths = append(replacement.aliasPaths, alias.fullPath)
		}
		return setUpdate(vaultPath, UpdateOptions{Files: []string{file}}, db, &updateResult, note, locations...)
	})
	plan.op, plan.dbPath, plan.args = "set", dbPath, opts
	plan.rewrites = []mutationRewrite{{
		path: vaultpath.Normalize(file), fullPath: fullPath, original: original, content: newContent, info: info, set: replacement,
	}}
	if err := plan.execute(db); err != nil {
		return nil, err
	}

	result.Changed = true
	result.Warnings = updateResult.Warnings
	return result, nil
}

func setIndexedAliases(vaultPath string, rm *resolveMaps, path vaultpath.Path, snapshot indexedRewriteSnapshot) ([]sharedIndexedRewrite, error) {
	if rm.nearest == nil {
		return nil, nil
	}
	return indexedRewriteAliases(newReadVaultDiskPathResolver(vaultPath), rm, map[vaultpath.Path]indexedRewriteSnapshot{path: snapshot})
}

func diagnoseUnchangedSet(vaultPath string, rm *resolveMaps, path vaultpath.Path, snapshot indexedRewriteSnapshot, aliases []sharedIndexedRewrite, locations ...Locations) ([]MetaWarning, error) {
	cfg, err := LoadConfig(vaultPath, locations...)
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
	content, info, err := readSetVersion(target, snapshot.info)
	if err != nil {
		return err
	}
	if signatureOf(info) != signatureOf(snapshot.info) || !bytes.Equal(content, snapshot.content) {
		return &forwardRewriteConflict{path: string(target)}
	}
	if err := probeSetLinkCount(target); err != nil {
		return err
	}
	for _, alias := range aliases {
		if err := checkSetTargetIdentity(alias.fullPath, target, snapshot.info); err != nil {
			return err
		}
	}
	if err := checkSetTargetIdentity(logical, target, snapshot.info); err != nil {
		return err
	}
	return checkSetTarget(target, snapshot.info, sameFileVersion)
}

type setReplacement struct {
	target     disk.Path
	published  os.FileInfo
	aliasPaths []disk.Path
}

func readSetSource(target disk.Path) ([]byte, os.FileInfo, error) {
	file, err := disk.Open(target)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("set requires a regular file: %s", target)
	}
	count, err := file.LinkCount(info)
	if err := checkSetLinkCount(file.Name(), count, err); err != nil {
		return nil, nil, err
	}
	content, err := io.ReadAll(file)
	return content, info, err
}

func checkSetLinkCount(name string, count uint64, err error) error {
	if err != nil {
		return fmt.Errorf("check hard link count for %s: %w", name, err)
	}
	return rejectSetHardlinks(diskPathFromOS(name), count)
}

func rejectSetHardlinks(path disk.Path, count uint64) error {
	if count >= 2 {
		return fmt.Errorf("%w: %s", errSetHardlinked, path)
	}
	return nil
}

func checkSetTargetIdentity(logical, target disk.Path, expected os.FileInfo) error {
	if logical != "" {
		info, err := disk.Stat(logical)
		if err != nil || !os.SameFile(expected, info) {
			return &forwardRewriteConflict{path: string(logical), cause: err}
		}
	}
	return checkSetTarget(target, expected, os.SameFile)
}

func checkSetTarget(target disk.Path, expected os.FileInfo, matches func(os.FileInfo, os.FileInfo) bool) error {
	info, err := disk.Lstat(target)
	if err != nil || !matches(expected, info) {
		return &forwardRewriteConflict{path: string(target), cause: err}
	}
	return nil
}

func readSetVersion(target disk.Path, expected os.FileInfo) ([]byte, os.FileInfo, error) {
	content, info, err := rereadRewriteFile(target)
	if err != nil || !os.SameFile(expected, info) {
		return nil, nil, &forwardRewriteConflict{path: string(target), cause: err}
	}
	return content, info, nil
}

func checkSetFileVersion(target disk.Path, expected os.FileInfo, original []byte) error {
	content, _, err := readSetVersion(target, expected)
	if err != nil {
		return err
	}
	if !bytes.Equal(original, content) {
		return &forwardRewriteConflict{path: string(target)}
	}
	return nil
}

func (set *setReplacement) verifySaved(logical disk.Path, content []byte) error {
	if err := checkSetFileVersion(set.target, set.published, content); err != nil {
		return err
	}
	for _, aliasPath := range set.aliasPaths {
		if err := checkSetTargetIdentity(aliasPath, set.target, set.published); err != nil {
			return err
		}
	}
	return checkSetTargetIdentity(logical, set.target, set.published)
}

func configureSetReplacement(temp *mutation.Writer, target disk.Path, expected os.FileInfo, perm os.FileMode) (err error) {
	file, err := mutation.OpenNoteForReplacement(target)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil || !os.SameFile(expected, info) {
		return &forwardRewriteConflict{path: string(target), cause: err}
	}
	count, err := file.LinkCount(info)
	if err := checkSetLinkCount(file.Name(), count, err); err != nil {
		return err
	}
	if err := temp.PreserveOwnership(file, info); err != nil {
		return fmt.Errorf("preserve ownership for %s: %w", target, err)
	}
	if err := temp.Chmod(perm); err != nil {
		return err
	}
	if err := temp.PreserveAttributes(file); err != nil {
		return fmt.Errorf("prepare replacement for %s: %w", target, err)
	}
	return nil
}

func colocatedSetPermissionError(dbPath disk.Path, target disk.Path, err error) error {
	if target == "" || !errors.Is(err, os.ErrPermission) {
		return err
	}
	indexParent, statErr := disk.Stat(disk.Dir(dbPath))
	if statErr != nil {
		return err
	}
	targetParent, statErr := disk.Stat(disk.Dir(target))
	if statErr != nil || !os.SameFile(indexParent, targetParent) {
		return err
	}
	return setParentPermissionError(err)
}

func setParentPermissionError(err error) error {
	if errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("atomic replacement requires write permission on the target's parent directory: %w", err)
	}
	return err
}

func replaceSetFile(target, logical disk.Path, expected os.FileInfo, original, content []byte, perm os.FileMode, restoring bool) (_ os.FileInfo, err error) {
	temp, err := mutation.StageNoteReplacement(target)
	if err != nil {
		return nil, setParentPermissionError(err)
	}
	var info os.FileInfo
	closed := false
	defer func() {
		if err == nil {
			return
		}
		cleanupErr := unlinkSetTemp(diskPathFromOS(temp.Name()), info)
		if errors.Is(cleanupErr, os.ErrPermission) {
			cleanupErr = removeSetTempAfterPermissionError(temp, info, closed, cleanupErr)
		}
		if !closed {
			err = errors.Join(err, temp.Close())
		}
		if cleanupErr != nil {
			err = wrapRollbackFailures(err, []rollbackFailure{{
				action: "remove unpublished temporary file", path: temp.Name(), err: cleanupErr,
			}})
		}
	}()
	n, writeErr := temp.Write(content)
	if writeErr == nil && n != len(content) {
		writeErr = io.ErrShortWrite
	}
	if writeErr == nil {
		writeErr = checkSetFileVersion(target, expected, original)
	}
	if writeErr == nil {
		writeErr = configureSetReplacement(temp, target, expected, perm)
	}
	info, statErr := temp.Stat()
	if err := errors.Join(writeErr, statErr); err != nil {
		return nil, err
	}
	closed = true
	if err := temp.Close(); err != nil {
		return nil, err
	}
	if restoring {
		err = checkSetTarget(target, expected, sameFileVersion)
	} else {
		err = checkSetTargetIdentity(logical, target, expected)
	}
	if err != nil {
		return nil, err
	}
	if err := mutation.PublishNoteReplacement(diskPathFromOS(temp.Name()), target); err != nil {
		return nil, setParentPermissionError(err)
	}
	return info, nil
}

func unlinkSetTemp(path disk.Path, expected os.FileInfo) error {
	if err := checkSetTargetIdentity("", path, expected); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	err := mutation.RemoveEntry(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func restoreSetBackup(backup rewriteBackup) []rollbackFailure {
	info := backup.writtenInfo
	current, currentInfo, err := readSetVersion(backup.setTarget, info)
	if err == nil && signatureOf(currentInfo) != signatureOf(info) {
		return []rollbackFailure{{action: "restore", path: backup.path, err: &rollbackContentConflict{}}}
	}
	if err == nil && !bytes.Equal(current, backup.content) {
		info, err = replaceSetFile(backup.setTarget, "", info, backup.writtenContent, backup.content, backup.perm, true)
	}
	if err != nil {
		var conflict *forwardRewriteConflict
		if errors.As(err, &conflict) {
			err = &rollbackContentConflict{cause: conflict.cause}
		}
		return []rollbackFailure{{action: "restore", path: backup.path, err: err}}
	}
	if err := restoreSetMtime(backup.setTarget, info, backup.mtime); err != nil {
		return []rollbackFailure{{action: "restore modification time for", path: backup.path, err: err}}
	}
	return nil
}

func restoreSetMtime(target disk.Path, expected os.FileInfo, mtime time.Time) error {
	if err := checkSetTarget(target, expected, sameFileVersion); err != nil {
		return &rollbackContentConflict{cause: err}
	}
	return setChtimes(target, mtime, mtime)
}

func rewriteFrontmatterValue(content []byte, key, value string, list []string) ([]byte, bool, error) {
	lines := strings.Split(string(content), "\n")
	end := frontmatterEnd(lines)
	doc := &yaml.Node{}
	if end >= 0 {
		var err error
		doc, err = decodeSetFrontmatterDocument(lines[:end+1])
		if err != nil {
			return nil, false, fmt.Errorf("invalid frontmatter source: %w", err)
		}
	}

	candidate, created, err := editFrontmatterValue(lines, end, doc, key, value, list)
	if err != nil {
		return nil, false, err
	}
	var original *yaml.Node
	if len(doc.Content) > 0 {
		original = doc.Content[0]
	}
	if err := validateSetFrontmatter(original, candidate, key, value, list); err != nil {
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

func editFrontmatterValue(lines []string, end int, doc *yaml.Node, key, value string, list []string) ([]byte, bool, error) {
	newLines := formatSetYAMLLines(key, value, list)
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
		case list != nil && valNode.Kind != yaml.SequenceNode:
			return nil, false, diagnostic.Errorf("frontmatter key %q has unsupported value; set supports scalar or sequence values for list writes", key)
		case list == nil && valNode.Kind == yaml.SequenceNode:
			return nil, false, diagnostic.Errorf("frontmatter key %q has sequence value; set supports scalar values only", key)
		case list == nil:
			return nil, false, diagnostic.Errorf("frontmatter key %q has unsupported value; set supports single-line scalar values only", key)
		}
		if mapping.Style&yaml.FlowStyle != 0 {
			return rewriteSetFlowMapping(lines, end, mapping, matchIndex, newLines)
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
		return rewriteSetFlowMapping(lines, end, mapping, -1, newLines)
	}
	lines = append(lines[:end], append(newLines, lines[end:]...)...)
	return []byte(strings.Join(lines, "\n")), true, nil
}

func validateSetFrontmatter(original *yaml.Node, content []byte, key, value string, list []string) error {
	lines := strings.Split(string(content), "\n")
	end := frontmatterEnd(lines)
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
	if !matchesSetValue(target, value, list) {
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

func matchesSetValue(node *yaml.Node, value string, list []string) bool {
	if node == nil {
		return false
	}
	if list == nil {
		return node.Kind == yaml.ScalarNode && node.Value == value
	}
	return node.Kind == yaml.SequenceNode && slices.EqualFunc(node.Content, list, func(item *yaml.Node, want string) bool {
		return item.Kind == yaml.ScalarNode && item.Tag == "!!str" && item.Value == want
	})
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

	yamlLines := splitFrontmatterYAMLLines(lines[:end+1])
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
		if offset, ok := utf8ColumnOffset(line.text, node.Column); ok {
			return line.byteOffset + offset, nil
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
	return r == ' ' || r == '\t' || isYAMLBlockLineBreak(r)
}

func formatSetYAMLLines(key, value string, list []string) []string {
	if key == yamlMergeKey {
		key = strconv.Quote(key)
	} else {
		key = formatSetYAMLValue(key)
	}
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
