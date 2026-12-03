// meta_check.go implements reference-existence checks for frontmatter values.
// Schema-conformance checks for required keys, types, and enums belong to
// meta_validate.go per ADR 0030.
package core

import (
	"fmt"

	"path/filepath"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
)

// MetaValueKind controls how meta-check interprets a frontmatter value.
type MetaValueKind string

const (
	// MetaKindPath treats values as raw path strings (markdown-link semantics:
	// "./"/"../" note-relative, "/" vault-relative, bare name basename).
	MetaKindPath MetaValueKind = "path"
	// MetaKindWikilink treats values as [[wikilink]] strings.
	MetaKindWikilink MetaValueKind = "wikilink"
	// MetaKindAuto classifies each value after trim: empty/URL skip, [[ prefix →
	// wikilink, otherwise path.
	MetaKindAuto MetaValueKind = "auto"
)

// MetaCheckOptions controls meta-check behavior.
type MetaCheckOptions struct {
	Keys    []string      // frontmatter keys to check (required, non-empty)
	Kind    MetaValueKind // how to interpret values
	Path    []string      // include globs for source notes (empty = all)
	Exclude []string      // exclude globs for source notes
}

// MetaIssueReason classifies why a meta value failed the check.
type MetaIssueReason string

const (
	ReasonNotFound    MetaIssueReason = "not_found"    // path/wikilink does not resolve
	ReasonAmbiguous   MetaIssueReason = "ambiguous"    // basename resolves to multiple notes
	ReasonVaultEscape MetaIssueReason = "vault_escape" // path escapes the vault
	ReasonNotWikilink MetaIssueReason = "not_wikilink" // kind=wikilink but value is not [[...]]
)

// MetaIssue is a single meta-check finding.
type MetaIssue struct {
	SourcePath string          // note holding the frontmatter key
	Key        string          // frontmatter key
	Value      string          // the raw value that failed
	Line       int             // 1-based file line where the value starts
	Reason     MetaIssueReason // why it failed
}

// MetaCheckResult holds meta-check findings.
type MetaCheckResult struct {
	Issues []MetaIssue
}

// MetaCheck verifies that the values of the given frontmatter keys resolve to
// existing vault paths. Values that build treats as URLs (see isURL) are
// allowed and skipped.
func MetaCheck(vaultPath string, opts MetaCheckOptions, locations ...Locations) (*MetaCheckResult, error) {
	if len(opts.Keys) == 0 {
		return nil, fmt.Errorf("at least one --key is required")
	}
	if opts.Kind != MetaKindPath && opts.Kind != MetaKindWikilink && opts.Kind != MetaKindAuto {
		return nil, diagnostic.Errorf("invalid kind %q (must be path, wikilink, or auto)", opts.Kind)
	}
	if err := validateGlobPatterns(opts.Path); err != nil {
		return nil, err
	}
	if err := validateGlobPatterns(opts.Exclude); err != nil {
		return nil, err
	}

	indexFiles, err := resolveIndexFiles(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	files, err := collectMarkdownFiles(vaultPath, indexFiles.matches)
	if err != nil {
		return nil, err
	}
	// Keep loading the config so meta-check retains its existing config
	// validation behavior. Build exclusions restrict index sources, not the
	// existing filesystem paths that frontmatter values may reference.
	if _, err := LoadConfig(vaultPath, locations...); err != nil {
		return nil, err
	}
	assetFiles, err := collectAssetFiles(vaultPath, indexFiles.matches)
	if err != nil {
		return nil, err
	}
	rm := newResolveMaps(files, assetFiles)
	diskResolver := newVaultDiskPathResolver(vaultPath)

	tx, closeIndex, err := openReadIndexAt(indexFiles.dbPath)
	if err != nil {
		return nil, err
	}
	defer closeIndex()

	keySet := make(map[string]bool, len(opts.Keys))
	for _, k := range opts.Keys {
		keySet[k] = true
	}

	// Fetch (source path, key, value, line) rows for the requested keys from notes
	// matching the path filter.
	ef := &ExcludeFilter{PathGlobs: opts.Exclude}
	inclSQL, inclArgs := pathIncludeSQL("n.path", opts.Path)
	exclSQL, exclArgs := ef.PathExcludeSQL("n.path")
	query := `SELECT n.path, m.key, m.value, m.line
		FROM meta m
		JOIN nodes n ON n.id = m.node_id
		WHERE n.type='note' AND n.exists_flag=1` + inclSQL + exclSQL + `
		ORDER BY n.path, m.key, m.value, m.line`
	args := append(append([]any{}, inclArgs...), exclArgs...)

	rows, err := tx.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := &MetaCheckResult{}
	for rows.Next() {
		var srcPath, key, value string
		var line int
		if err := rows.Scan(&srcPath, &key, &value, &line); err != nil {
			return nil, err
		}
		if !keySet[key] {
			continue
		}
		if issue, ok := checkMetaValue(diskResolver, srcPath, key, value, line, opts.Kind, rm); ok {
			result.Issues = append(result.Issues, issue)
		}
	}
	return result, rows.Err()
}

// checkMetaValue resolves a single value and returns a MetaIssue if it fails.
// ok is false for valid values, URL/empty values, and ordinary strings with
// complete wikilinks in auto mode.
func checkMetaValue(diskResolver *vaultDiskPathResolver, srcPath, key, value string, line int, kind MetaValueKind, rm *resolveMaps) (MetaIssue, bool) {
	v := strings.TrimSpace(value)
	if v == "" || isURL(v) {
		return MetaIssue{}, false // empty or URL: allowed
	}

	issue := MetaIssue{SourcePath: srcPath, Key: key, Value: value, Line: line}

	checkKind := kind
	if kind == MetaKindAuto {
		if _, ok := singleFrontmatterWikilink(value, 0); ok {
			checkKind = MetaKindWikilink
		} else if len(parseWikiLinks(value, value, 0)) > 0 {
			return MetaIssue{}, false // ordinary string containing link syntax
		} else if strings.HasPrefix(v, "[[") {
			checkKind = MetaKindWikilink
		} else {
			checkKind = MetaKindPath
		}
	}

	var occ linkOccur
	switch checkKind {
	case MetaKindWikilink:
		link, ok := singleFrontmatterWikilink(value, 0)
		if !ok {
			issue.Reason = ReasonNotWikilink
			return issue, true
		}
		occ = link
	default: // MetaKindPath
		if strings.HasSuffix(v, "/") {
			if ok, escaped := directoryMetaValueExists(diskResolver, srcPath, v); ok {
				return MetaIssue{}, false
			} else if escaped {
				issue.Reason = ReasonVaultEscape
				return issue, true
			}
			issue.Reason = ReasonNotFound
			return issue, true
		}
		var ok bool
		occ, ok = frontmatterPathOccur(v, 0)
		if !ok {
			// frontmatterPathOccur skips URLs (handled above) and wikilinks.
			issue.Reason = ReasonNotFound
			return issue, true
		}
	}

	// Ambiguous basename: resolves to multiple notes.
	if occ.isBasename && isAmbiguousBasenameLink(occ.target, rm) {
		issue.Reason = ReasonAmbiguous
		return issue, true
	}

	resolved, err := resolveFrontmatterPathDry(srcPath, occ, rm)
	if err != nil {
		issue.Reason = ReasonVaultEscape
		return issue, true
	}
	if resolved == "" {
		issue.Reason = ReasonNotFound
		return issue, true
	}
	return MetaIssue{}, false
}

func directoryMetaValueExists(diskResolver *vaultDiskPathResolver, srcPath, value string) (exists bool, escaped bool) {
	target := normalizeTextNFC(value)
	var resolved string
	if isRelativePath(target) {
		if escapesVault(srcPath, target) {
			return false, true
		}
		resolved = NormalizePath(filepath.Join(filepath.Dir(srcPath), target))
	} else {
		if pathEscapesVault(target) {
			return false, true
		}
		resolved = NormalizePath(strings.TrimPrefix(target, "/"))
	}
	diskPath, err := diskResolver.existingPath(logicalPathOf(resolved))
	if err != nil {
		return false, false
	}
	info, err := disk.Stat(diskPath)
	return err == nil && info.IsDir(), false
}
