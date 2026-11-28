package core

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// DisambiguateOptions controls which basename links to rewrite.
type DisambiguateOptions struct {
	Name   string   // basename to disambiguate (required)
	Target string   // target file path (required if multiple candidates)
	Files  []string // limit rewriting to these source files
}

// DisambiguateResult reports the outcome of the disambiguate operation.
type DisambiguateResult struct {
	Rewritten []RewrittenLink
}

// Disambiguate rewrites basename links to full paths for the given basename.
func Disambiguate(vaultPath string, opts DisambiguateOptions, locations ...Locations) (*DisambiguateResult, error) {
	mutation, err := BeginIndexMutation(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer mutation.Close()
	return mutation.Disambiguate(opts)
}

// Disambiguate runs the operation while the mutation holds the selected index lock.
func (m *IndexMutation) Disambiguate(opts DisambiguateOptions) (result *DisambiguateResult, resultErr error) {
	vaultPath, dbPath, locations := m.vaultPath, m.dbPath, m.locations
	db, err := openDBCheckedAt(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	cfg, err := LoadConfig(vaultPath, locations...)
	if err != nil {
		return nil, err
	}

	// Find candidate notes matching the basename.
	nameKey := strings.TrimSuffix(strings.ToLower(normalizeTextNFC(opts.Name)), ".md")

	rows, err := db.Query("SELECT id, path FROM nodes WHERE type='note' AND exists_flag=1")
	if err != nil {
		return nil, err
	}
	type candidate struct {
		id   int64
		path string
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.path); err != nil {
			rows.Close()
			return nil, err
		}
		if basenameKey(c.path) == nameKey {
			candidates = append(candidates, c)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Determine target.
	var candidatePaths []string
	for _, c := range candidates {
		candidatePaths = append(candidatePaths, c.path)
	}
	targetPath, err := resolveDisambiguateTarget(opts.Name, candidatePaths, opts.Target)
	if err != nil {
		return nil, err
	}
	var target candidate
	for _, c := range candidates {
		if c.path == targetPath {
			target = c
			break
		}
	}

	// Validate --file flags.
	fileScope := make(map[string]bool)
	for _, f := range opts.Files {
		np := NormalizePath(f)
		// Check that the file is registered as a note.
		var id int64
		err := db.QueryRow("SELECT id FROM nodes WHERE node_key = ? AND type = 'note'",
			noteKey(np)).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: %s", ErrFileNotRegistered, np)
		}
		if err != nil {
			return nil, err
		}
		fileScope[np] = true
	}

	// Get incoming edges pointing to the selected real note.
	rewriteLinkTypeSQL, rewriteLinkTypeArgs := linkTypeSQLIn("e.link_type", rewriteLinkTypes)
	edgeRows, err := db.Query(fmt.Sprintf(
		`SELECT e.id, e.raw_link, e.link_type, e.line_start, sn.path, sn.id, e.in_table
		 FROM edges e
		 JOIN nodes sn ON sn.id = e.source_id AND sn.exists_flag = 1
		 WHERE e.target_id = ? AND %s`, rewriteLinkTypeSQL),
		append([]any{target.id}, rewriteLinkTypeArgs...)...)
	if err != nil {
		return nil, err
	}
	var rewrites []rewriteEntry
	for edgeRows.Next() {
		var re rewriteEntry
		if err := edgeRows.Scan(&re.edgeID, &re.rawLink, &re.linkType, &re.lineStart, &re.sourcePath, &re.sourceID, &re.inTable); err != nil {
			edgeRows.Close()
			return nil, err
		}
		// Filter: only basename links can be made explicit.
		if !isBasenameRawLink(re.rawLink, re.linkType, re.inTable) {
			continue
		}
		// Filter: skip self-references.
		if re.sourcePath == target.path {
			continue
		}
		// Filter: --file scope.
		if len(fileScope) > 0 && !fileScope[re.sourcePath] {
			continue
		}
		// Compute new raw link.
		newRawLink := rewriteRawLink(re.rawLink, re.linkType, target.path, re.inTable)
		if newRawLink == re.rawLink {
			continue // no change needed
		}
		re.newRawLink = newRawLink
		rewrites = append(rewrites, re)
	}
	edgeRows.Close()
	if err := edgeRows.Err(); err != nil {
		return nil, err
	}

	// No rewrites needed.
	if len(rewrites) == 0 {
		return &DisambiguateResult{}, nil
	}

	// Stale check on source files.
	diskPaths := newVaultDiskPathResolver(vaultPath)
	if err := checkRewriteSourcesFresh(db, diskPaths, rewrites); err != nil {
		return nil, err
	}

	preparedRewrites, err := prepareFileRewrites(vaultPath, rewrites)
	if err != nil {
		return nil, err
	}
	rm, err := buildMapsFromDB(db)
	if err != nil {
		return nil, err
	}
	if err := prepareReindexedRewrites(db, cfg.Meta.LinkKeys, preparedRewrites, rm, nil); err != nil {
		return nil, err
	}
	record, err := startMutationRecord(dbPath, "disambiguate", opts, rewriteFiles(preparedRewrites))
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() { finishMutationRecord(record, committed, &resultErr) }()

	newMtimes, backups, rollbackFailures, applyErr := applyPreparedFileRewrites(preparedRewrites)
	if applyErr != nil {
		return nil, wrapRollbackFailures(applyErr, rollbackFailures)
	}

	// Reindex the rewritten notes in a transaction.
	tx, err := db.Begin()
	if err != nil {
		return nil, wrapRollbackFailures(err, restoreBackupFiles(vaultPath, backups))
	}
	defer func() {
		if !committed {
			tx.Rollback()
			resultErr = wrapRollbackFailures(resultErr, restoreBackupFiles(vaultPath, backups))
		}
	}()

	result = &DisambiguateResult{}
	rewritten, err := indexExternalRewrites(tx, cfg.Meta, rm, preparedRewrites, rewrites, newMtimes)
	if err != nil {
		return nil, err
	}
	result.Rewritten = append(result.Rewritten, rewritten...)

	if err := invalidateBuildState(tx); err != nil {
		return nil, err
	}
	if err := verifySavedFileRewrites(preparedRewrites); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true

	return result, nil
}

// resolveDisambiguateTarget picks the target path from candidates.
// If target is specified, it normalizes and matches against candidates.
// If target is empty and there is exactly one candidate, it auto-selects.
// Otherwise it returns an error listing candidates.
func resolveDisambiguateTarget(name string, candidates []string, target string) (string, error) {
	if len(candidates) == 0 {
		return "", fmt.Errorf("no note found with basename: %s", name)
	}
	if target != "" {
		normalized := NormalizePath(target)
		normalizedMd := normalized
		if !strings.HasSuffix(strings.ToLower(normalized), ".md") {
			normalizedMd = normalized + ".md"
		}
		for _, c := range candidates {
			if c == normalized || c == normalizedMd {
				return c, nil
			}
		}
		return "", fmt.Errorf("target not found among candidates: %s", target)
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	return "", fmt.Errorf("multiple candidates for basename %s, --target is required: %s",
		name, strings.Join(candidates, ", "))
}

// DisambiguateScan rewrites basename links to full paths without using the DB.
// It scans all .md files in the vault directly.
func DisambiguateScan(vaultPath string, opts DisambiguateOptions, locations ...Locations) (*DisambiguateResult, error) {
	rewrites, err := scanAndRewrite(vaultPath, scanRewriteOptions{
		Prepare: func(files, _ []string) (scanRewritePlan, error) {
			nameKey := strings.TrimSuffix(strings.ToLower(normalizeTextNFC(opts.Name)), ".md")
			fileSet := make(map[string]bool, len(files))
			var candidates []string
			for _, f := range files {
				fileSet[f] = true
				if basenameKey(f) == nameKey {
					candidates = append(candidates, f)
				}
			}
			targetPath, err := resolveDisambiguateTarget(opts.Name, candidates, opts.Target)
			if err != nil {
				return scanRewritePlan{}, err
			}
			fileScope := make(map[string]bool, len(opts.Files))
			for _, f := range opts.Files {
				np := NormalizePath(f)
				if !fileSet[np] {
					return scanRewritePlan{}, fmt.Errorf("%w: %s", ErrFileNotFound, np)
				}
				fileScope[np] = true
			}
			scanFiles := files
			if len(fileScope) > 0 {
				scanFiles = nil
				for _, f := range files {
					if fileScope[f] && f != targetPath {
						scanFiles = append(scanFiles, f)
					}
				}
			} else {
				scanFiles = nil
				for _, f := range files {
					if f != targetPath {
						scanFiles = append(scanFiles, f)
					}
				}
			}
			return scanRewritePlan{Files: scanFiles, Rewrite: func(sourcePath string, content []byte) ([]rewriteEntry, error) {
				links := parseLinks(string(content)).Links
				var entries []rewriteEntry
				for _, lo := range links {
					if !isPathLinkType(lo.linkType) || !lo.isBasename {
						continue
					}
					// Only strip the Markdown suffix; other dots belong to the note name.
					targetName := strings.TrimSuffix(strings.ToLower(normalizeTextNFC(filepath.Base(lo.target))), ".md")
					if targetName != nameKey {
						continue
					}

					newRawLink := rewriteRawLink(lo.rawLink, lo.linkType, targetPath, lo.inTable)
					if newRawLink == lo.rawLink {
						continue
					}

					entries = append(entries, rewriteEntry{
						inTable:    lo.inTable,
						rawLink:    lo.rawLink,
						linkType:   lo.linkType,
						lineStart:  lo.lineStart,
						sourcePath: sourcePath,
						sourceID:   0,
						newRawLink: newRawLink,
					})
				}
				return entries, nil
			}}, nil
		},
	}, locations...)
	if err != nil {
		return nil, err
	}

	if len(rewrites) == 0 {
		return &DisambiguateResult{}, nil
	}

	// Build result.
	result := &DisambiguateResult{}
	for _, re := range rewrites {
		result.Rewritten = append(result.Rewritten, RewrittenLink{
			File:    re.sourcePath,
			OldLink: re.rawLink,
			NewLink: re.newRawLink,
		})
	}

	return result, nil
}

// isLinkBrokenForScan checks if a path link target does not resolve to any
// known file in the vault. Used by Repair to detect broken path links.
func isLinkBrokenForScan(sourcePath string, lo linkOccur, pathSetLower map[string]bool) bool {
	target := lo.target

	var resolved string
	if lo.isRelative {
		resolved = NormalizePath(filepath.Join(filepath.Dir(sourcePath), target))
	} else if strings.HasPrefix(target, "/") {
		resolved = strings.TrimPrefix(target, "/")
	} else {
		resolved = target
	}

	lower := strings.ToLower(resolved)
	if pathSetLower[lower] {
		return false
	}
	// Try with .md extension.
	if !strings.HasSuffix(lower, ".md") && pathSetLower[lower+".md"] {
		return false
	}
	return true
}
