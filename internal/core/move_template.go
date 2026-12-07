package core

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"golang.org/x/text/cases"
)

// MoveTemplateOptions controls destination expansion for move --to-template.
type MoveTemplateOptions struct {
	From      string // vault-relative source note path or directory
	Template  string // destination template
	Directory bool   // expand every registered note under From as a directory prefix
}

// MoveTemplate expands move --to-template destinations and executes the planned
// note moves as a single all-or-nothing batch.
func MoveTemplate(vaultPath string, opts MoveTemplateOptions, locations ...Locations) (*MoveDirResult, error) {
	mutation, err := BeginIndexWrite(vaultPath, IndexWritePolicy{}, locations...)
	if err != nil {
		return nil, err
	}
	defer mutation.Close()
	return mutation.MoveTemplate(opts)
}

// MoveTemplate runs the operation while the mutation holds the selected index lock.
func (m *IndexMutation) MoveTemplate(opts MoveTemplateOptions) (*MoveDirResult, error) {
	return (ConfiguredIndexMutation{mutation: m}).MoveTemplate(opts)
}

// MoveTemplate uses the configuration validated under the writer lock.
func (configured ConfiguredIndexMutation) MoveTemplate(opts MoveTemplateOptions) (*MoveDirResult, error) {
	m := configured.mutation
	vaultPath, dbPath := m.vaultPath, m.dbPath
	db, err := openWriteIndexAt(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	cfg, err := configured.loadConfig()
	if err != nil {
		return nil, err
	}

	indexFiles := m.indexFiles
	diskPaths := newReadVaultDiskPathResolver(vaultPath)
	prepared, err := prepareMoveTemplate(diskPaths, db, opts, indexFiles)
	if err != nil {
		return nil, err
	}
	return executeMoves(diskPaths, db, cfg, prepared, indexFiles, opts)
}

func prepareMoveTemplate(diskPaths *vaultDiskPathResolver, db dbExecer, opts MoveTemplateOptions, indexFiles *indexFileMatcher) (*moveBatch, error) {
	moves, err := loadMoveTemplateMovesFromDB(db, opts)
	if err != nil {
		return nil, err
	}
	if err := checkMoveSourcesProtectIndex(diskPaths, moves, indexFiles); err != nil {
		return nil, err
	}
	if err := checkDuplicateMoveDestinations(moves); err != nil {
		return nil, err
	}
	if err := checkDestinationsFree(db, moves); err != nil {
		return nil, err
	}
	needDiskMove, err := classifyDiskState(diskPaths, moves)
	if err != nil {
		return nil, err
	}
	if needDiskMove && len(moves) > 1 {
		mode, err := wikilinkModeFromIndex(db)
		if err != nil {
			return nil, err
		}
		changed, err := alignTemplateMoveParents(diskPaths.vaultPath, moves, mode)
		if err != nil {
			return nil, err
		}
		if changed {
			if err := checkDuplicateMoveDestinations(moves); err != nil {
				return nil, err
			}
			if err := checkDestinationsFree(db, moves); err != nil {
				return nil, err
			}
		}
	}
	if err := checkMovedFilesNotStale(string(diskPaths.vaultPath), moves, needDiskMove); err != nil {
		return nil, err
	}
	return &moveBatch{moves: moves, needDiskMove: needDiskMove}, nil
}

type templateMoveParent struct {
	existingAncestor disk.Path
	children         []templateMoveChild
}

type templateMoveChild struct {
	name   string
	parent *templateMoveParent
}

func alignTemplateMoveParents(vault disk.Path, moves []moveInfo, mode WikilinkMode) (bool, error) {
	existing := make(map[moveParentIdentity]*templateMoveParent)
	parents := make([]*templateMoveParent, len(moves))
	changed := false
	for i := range moves {
		move := &moves[i]
		parent := disk.Dir(move.toDisk)
		resolved, plannedParent, err := resolveTemplateMoveParent(parent, existing)
		if err != nil {
			return false, err
		}
		parents[i] = plannedParent
		if resolved == parent {
			continue
		}
		move.toDisk = disk.Join(resolved, disk.Base(move.toDisk))
		relative, err := disk.Rel(vault, move.toDisk)
		if err != nil {
			return false, err
		}
		move.to = logicalPathOf(relative)
		changed = true
	}
	if err := checkTemplateDestinationEntries(vault, moves, parents, mode); err != nil {
		return false, err
	}
	return changed, nil
}

func resolveTemplateMoveParent(path disk.Path, existing map[moveParentIdentity]*templateMoveParent) (disk.Path, *templateMoveParent, error) {
	info, err := disk.Stat(path)
	if err == nil {
		key, err := identifyMoveParent(path, info)
		if err != nil {
			return "", nil, err
		}
		if existing[key] == nil {
			existing[key] = &templateMoveParent{existingAncestor: path}
		}
		return path, existing[key], nil
	}
	if !os.IsNotExist(err) || disk.Dir(path) == path {
		return "", nil, err
	}
	resolved, parent, err := resolveTemplateMoveParent(disk.Dir(path), existing)
	if err != nil {
		return "", nil, err
	}
	name := disk.Base(path)
	for _, child := range parent.children {
		if name == child.name {
			return disk.Join(resolved, name), child.parent, nil
		}
		matches, err := templateEntryNamesMatch(parent, name, child.name)
		if err != nil {
			return "", nil, err
		}
		if matches {
			if normalizeTextNFC(name) == normalizeTextNFC(child.name) {
				return disk.Join(resolved, name), child.parent, nil
			}
			return disk.Join(resolved, child.name), child.parent, nil
		}
	}
	child := &templateMoveParent{existingAncestor: parent.existingAncestor}
	parent.children = append(parent.children, templateMoveChild{name: name, parent: child})
	return disk.Join(resolved, name), child, nil
}

func validateMoveTemplateOptions(opts MoveTemplateOptions) (string, error) {
	from := NormalizePath(opts.From)
	if opts.Template == "" {
		return "", fmt.Errorf("--to-template is required")
	}
	if filepath.IsAbs(from) {
		return "", fmt.Errorf("source path must be vault-relative: %s", from)
	}
	if pathEscapesVault(from) {
		return "", fmt.Errorf("source path escapes vault: %s", from)
	}
	return from, nil
}

func loadMoveTemplateMovesFromDB(db dbExecer, opts MoveTemplateOptions) ([]moveInfo, error) {
	from, err := validateMoveTemplateOptions(opts)
	if err != nil {
		return nil, err
	}
	if opts.Directory {
		fromDir := strings.TrimSuffix(from, "/")
		paths, err := listDirNodesByType(db, fromDir, NodeTypeNote)
		if err != nil {
			return nil, err
		}
		if len(paths) == 0 {
			return nil, fmt.Errorf("no notes registered under directory for --to-template: %s", fromDir)
		}
		sort.Strings(paths)
		moves := make([]moveInfo, 0, len(paths))
		for _, path := range paths {
			move, err := loadMoveTemplateMoveFromDB(db, path, opts.Template)
			if err != nil {
				return nil, err
			}
			moves = append(moves, move)
		}
		return moves, nil
	}
	move, err := loadMoveTemplateMoveFromDB(db, from, opts.Template)
	if err != nil {
		return nil, err
	}
	return []moveInfo{move}, nil
}

func loadMoveTemplateMoveFromDB(db dbExecer, from, template string) (moveInfo, error) {
	nodeID, err := lookupTemplateSourceNote(db, from)
	if err != nil {
		return moveInfo{}, err
	}
	meta, err := queryMetaByNode(db, nodeID)
	if err != nil {
		return moveInfo{}, err
	}
	to, err := expandMoveTemplate(template, metaRowsByKey(meta), filepath.Base(from))
	if err != nil {
		return moveInfo{}, err
	}
	if err := validateExpandedMoveTemplatePath(to); err != nil {
		return moveInfo{}, err
	}
	toName := to
	to = NormalizePath(to)
	if err := validateExpandedMoveTemplatePath(to); err != nil {
		return moveInfo{}, err
	}
	if from == to {
		return moveInfo{}, fmt.Errorf("source and destination are the same: %s", from)
	}
	signature, err := indexedFileSignature(db, nodeID)
	if err != nil {
		return moveInfo{}, err
	}
	return moveInfo{from: logicalPathOf(from), to: logicalPathOf(to), toName: toName, nodeID: nodeID, signature: signature}, nil
}

func lookupTemplateSourceNote(db dbExecer, from string) (int64, error) {
	var id int64
	err := db.QueryRow(
		"SELECT id FROM nodes WHERE path = ? AND type = 'note' AND exists_flag = 1",
		from,
	).Scan(&id)
	if err == nil {
		return id, nil
	}
	return 0, templateSourceNoteError(err, from)
}

func templateSourceNoteError(err error, from string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("source must be a registered note for --to-template: %s", from)
	}
	return err
}

func metaRowsByKey(rows []MetaRow) map[string][]MetaRow {
	values := make(map[string][]MetaRow, len(rows))
	for _, row := range rows {
		values[row.Key] = append(values[row.Key], row)
	}
	return values
}

func expandMoveTemplate(template string, values map[string][]MetaRow, basenameValue string) (string, error) {
	var out strings.Builder
	for i := 0; i < len(template); {
		switch template[i] {
		case '{':
			end := strings.IndexByte(template[i+1:], '}')
			if end < 0 {
				return "", fmt.Errorf("unterminated template placeholder")
			}
			expr := template[i+1 : i+1+end]
			expanded, err := expandMoveTemplatePlaceholder(expr, values, basenameValue)
			if err != nil {
				return "", err
			}
			out.WriteString(expanded)
			i += end + 2
		case '}':
			return "", fmt.Errorf("unmatched template placeholder close")
		default:
			out.WriteByte(template[i])
			i++
		}
	}
	return out.String(), nil
}

func expandMoveTemplatePlaceholder(expr string, values map[string][]MetaRow, basenameValue string) (string, error) {
	if expr == "" {
		return "", fmt.Errorf("empty template placeholder")
	}
	if strings.Contains(expr, "{") {
		return "", fmt.Errorf("nested template placeholder")
	}
	fieldSpec, fallback, hasFallback := strings.Cut(expr, "|")
	field, part, hasPart := strings.Cut(fieldSpec, ":")
	if field == "" {
		return "", fmt.Errorf("empty template field")
	}
	if field == "basename" {
		if hasFallback || hasPart {
			return "", fmt.Errorf("{basename} does not support fallback or date extraction")
		}
		return basenameValue, nil
	}
	if hasPart && part != "year" && part != "month" && part != "day" {
		return "", fmt.Errorf("unsupported template date extraction: %s", part)
	}
	fieldRows, ok := values[field]
	if !ok {
		if hasFallback {
			if err := validateExpandedMoveTemplatePlaceholderValue(field, fallback); err != nil {
				return "", err
			}
			return fallback, nil
		}
		return "", fmt.Errorf("template field missing: %s", field)
	}
	if len(fieldRows) != 1 {
		return "", fmt.Errorf("template field has multiple values: %s", field)
	}
	value := fieldRows[0].Value
	if !hasPart {
		if err := validateExpandedMoveTemplatePlaceholderValue(field, value); err != nil {
			return "", err
		}
		return value, nil
	}
	dateValue := fieldRows[0].SortValue
	if dateValue == "" {
		dateValue = value
	}
	normalized, warning := normalizeDate(dateValue)
	if warning != "" {
		return "", diagnostic.Errorf("template field %s cannot be parsed as date for %s extraction: %q", field, part, value)
	}
	switch part {
	case "year":
		return normalized[:4], nil
	case "month":
		return normalized[5:7], nil
	default:
		return normalized[8:10], nil
	}
}

func validateExpandedMoveTemplatePlaceholderValue(field, value string) error {
	if strings.Contains(value, "/") {
		return fmt.Errorf("expanded template placeholder value contains /: %s", field)
	}
	return nil
}

func validateExpandedMoveTemplatePath(path string) error {
	if path == "" || path == "." {
		return fmt.Errorf("expanded destination path is empty")
	}
	if filepath.IsAbs(path) {
		return fmt.Errorf("expanded destination path must be vault-relative: %s", path)
	}
	if pathEscapesVault(path) {
		return fmt.Errorf("expanded destination path escapes vault: %s", path)
	}
	if strings.HasSuffix(path, "/") {
		return fmt.Errorf("expanded destination path must be a file path: %s", path)
	}
	return nil
}

func checkDuplicateMoveDestinations(moves []moveInfo) error {
	seen := make(map[string]string, len(moves))
	for _, m := range moves {
		if previous, ok := seen[m.to.normalized]; ok {
			return fmt.Errorf("duplicate expanded destination path: %s (from %s and %s)", m.to, previous, m.from)
		}
		seen[m.to.normalized] = m.from.normalized
	}
	return nil
}

func checkTemplateDestinationEntries(vault disk.Path, moves []moveInfo, parents []*templateMoveParent, mode WikilinkMode) error {
	destinations := make(map[string]struct{}, len(moves))
	for _, move := range moves {
		destinations[move.to.normalized] = struct{}{}
	}
	type destinationKey struct {
		parent     *templateMoveParent
		foldedName string
	}
	claimed := make(map[destinationKey][]disk.Path, len(moves))
	fold := cases.Fold()
	routes := moveDestinations{vault: disk.Join(vault, ".")}
	for i, move := range moves {
		for parent := path.Dir(move.to.normalized); parent != "."; parent = path.Dir(parent) {
			if _, exists := destinations[parent]; exists {
				return templateDestinationIsParent(parent)
			}
		}
		parent := parents[i]
		name := disk.Base(move.toDisk)
		for _, child := range parent.children {
			matches, err := templateEntryNamesMatch(parent, name, child.name)
			if err != nil {
				return err
			}
			if matches {
				return templateDestinationIsParent(move.to.normalized)
			}
		}
		key := destinationKey{parent, fold.String(normalizeTextNFC(name))}
		for _, previous := range claimed[key] {
			matches, err := templateEntriesConflict(parent, &routes, move.toDisk, previous, mode)
			if err != nil {
				return err
			}
			if matches {
				return fmt.Errorf("%w: %s", ErrAlreadyExistsOnDisk, move.to)
			}
		}
		claimed[key] = append(claimed[key], move.toDisk)
	}
	return nil
}

func templateEntriesConflict(parent *templateMoveParent, routes *moveDestinations, path, previous disk.Path, mode WikilinkMode) (bool, error) {
	name, other := disk.Base(path), disk.Base(previous)
	matches, err := templateEntryNamesMatch(parent, name, other)
	if matches || err != nil || normalizeTextNFC(name) != normalizeTextNFC(other) {
		return matches, err
	}
	if mode.usesNearestBasename() {
		return true, nil
	}
	first, err := existingTemplateParentRoute(routes, disk.Dir(path))
	if err != nil {
		return false, err
	}
	second, err := existingTemplateParentRoute(routes, disk.Dir(previous))
	if err != nil {
		return false, err
	}
	return moveRoutesShareNormalizedEntry(first.symlinks, second.symlinks), nil
}

func existingTemplateParentRoute(routes *moveDestinations, parent disk.Path) (moveParentRoute, error) {
	for {
		if _, err := disk.Stat(parent); !os.IsNotExist(err) || disk.Dir(parent) == parent {
			return routes.parentRoute(parent)
		}
		parent = disk.Dir(parent)
	}
}

func templateEntryNamesMatch(parent *templateMoveParent, name, other string) (bool, error) {
	if name == other {
		return true, nil
	}
	normalizedName, normalizedOther := normalizeTextNFC(name), normalizeTextNFC(other)
	if (name != normalizedName || other != normalizedOther) && strings.EqualFold(normalizedName, normalizedOther) {
		normalizes, err := diskNormalizesNewNames(parent.existingAncestor)
		if err != nil {
			return false, err
		}
		if normalizes {
			name, other = normalizedName, normalizedOther
			if name == other {
				return true, nil
			}
		}
	}
	return missingDiskNamesMatch(parent.existingAncestor, name, other)
}

func templateDestinationIsParent(path string) error {
	return fmt.Errorf("%w: %s is also a parent directory", ErrAlreadyExistsOnDisk, path)
}
