// meta_check.go implements reference-existence checks for frontmatter values.
// Schema-conformance checks for required keys, types, and enums belong to
// meta_validate.go per ADR 0043.
package core

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"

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
// existing vault paths. URLs and values that point outside the vault are skipped.
func MetaCheck(vaultPath string, opts MetaCheckOptions, locations ...Locations) (*MetaCheckResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).MetaCheck(opts)
}

// MetaCheck uses the configuration selected for this command.
func (v ConfiguredVault) MetaCheck(opts MetaCheckOptions) (*MetaCheckResult, error) {
	vaultPath, locations := v.vaultPath, v.locations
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
	skipCandidate := func(path disk.Path, entry os.DirEntry) (bool, error) {
		excluded, err := indexFiles.matches(path)
		if excluded || err != nil || entry.Type()&os.ModeSymlink == 0 {
			return excluded, err
		}
		_, err = disk.Stat(path)
		return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR), nil
	}
	files, err := collectVaultFiles(vaultPath, NodeTypeNote, skipCandidate, nil)
	if err != nil {
		return nil, err
	}
	// Keep loading the config so meta-check retains its existing config
	// validation behavior. Build exclusions restrict index sources, not the
	// existing filesystem paths that frontmatter values may reference.
	if _, err := v.loadConfig(); err != nil {
		return nil, err
	}
	assetFiles, err := collectVaultFiles(vaultPath, NodeTypeAsset, skipCandidate, nil)
	if err != nil {
		return nil, err
	}
	diskResolver := newVaultDiskPathResolver(vaultPath)

	tx, closeIndex, err := openReadIndexAt(indexFiles.dbPath)
	if err != nil {
		return nil, err
	}
	defer closeIndex()
	mode, err := wikilinkModeFromIndex(tx)
	if err != nil {
		return nil, err
	}
	if opts.Kind == MetaKindWikilink && !mode.recognizesWikilinks() {
		return nil, diagnostic.Errorf("--kind wikilink is unavailable in wikilink mode off")
	}
	var spellings map[logicalPath]string
	if mode.usesNearestBasename() {
		spellings, err = loadNearestPathSpellings(tx)
		if err != nil {
			return nil, err
		}
	}
	rm := resolveMapsForMode(files, assetFiles, mode, spellings)

	keySet := make(map[string]bool, len(opts.Keys))
	for _, k := range opts.Keys {
		keySet[k] = true
	}

	ef := &ExcludeFilter{PathGlobs: opts.Exclude}
	inclSQL, inclArgs := pathIncludeSQL("n.path", opts.Path)
	exclSQL, exclArgs := ef.PathExcludeSQL("n.path")
	const query = `SELECT n.path, n.mtime_ns, n.size, m.key, m.value, m.line
		FROM meta m
		JOIN nodes n ON n.id = m.node_id
		WHERE n.type='note' AND n.exists_flag=1`

	rows, err := querySelectedMeta(tx, query, inclSQL+exclSQL, append(inclArgs, exclArgs...), keySet)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := &MetaCheckResult{}
	checkBlockStyle := opts.Kind != MetaKindPath && mode.recognizesWikilinks()
	bodies := newQueryBodies(vaultPath)
	var loadedSource string
	var blockScalars map[FrontmatterEntry]int
	for rows.Next() {
		var srcPath string
		var mtime, size sql.NullInt64
		var entry FrontmatterEntry
		if err := rows.Scan(&srcPath, &mtime, &size, &entry.Key, &entry.Value, &entry.Line); err != nil {
			return nil, err
		}
		if !keySet[entry.Key] {
			continue
		}
		issue, ok := checkMetaValue(diskResolver, srcPath, entry.Key, entry.Value, entry.Line, opts.Kind, rm)
		if !ok {
			continue
		}
		if checkBlockStyle && mtime.Valid && size.Valid && strings.Contains(entry.Value, "[[") {
			if loadedSource != srcPath {
				loadedSource = srcPath
				source := contentSource{path: srcPath, signature: fileSignature{mtimeNS: mtime.Int64, size: size.Int64}}
				blockScalars = indexedBlockScalars(bodies, source, keySet)
			}
			if blockScalars[entry] > 0 && len(parseWikiLinks(entry.Value, entry.Value, 0)) > 0 {
				blockScalars[entry]--
				continue
			}
		}
		result.Issues = append(result.Issues, issue)
	}
	return result, rows.Err()
}

func indexedBlockScalars(bodies *queryBodies, source contentSource, keys map[string]bool) map[FrontmatterEntry]int {
	body := newQueryBody(bodies.diskPaths, source)
	if body.readErr != nil {
		return nil
	}
	text, err := bodies.readLocationText(body)
	if err != nil {
		return nil
	}
	lines := strings.Split(text, "\n")
	end := frontmatterEnd(lines)
	if end < 0 {
		return nil
	}
	mapping, err := parseFrontmatterMapping(lines[:end+1])
	if err != nil {
		return nil
	}
	blockScalars := make(map[FrontmatterEntry]int)
	frontmatter := splitFrontmatterYAMLLines(lines[:end+1])
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		key := mapping.Content[i].Value
		if !keys[key] {
			continue
		}
		for entry, node := range frontmatter.metaValues(key, mapping.Content[i+1]) {
			if isFrontmatterBlockScalar(node) {
				blockScalars[entry]++
			}
		}
	}
	return blockScalars
}

// checkMetaValue resolves a single value and returns a MetaIssue if it fails.
// ok is false for valid values, URL/empty values, paths outside the vault,
// and ordinary strings containing wikilinks in auto mode.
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

	if checkKind == MetaKindWikilink && !rm.mode.recognizesWikilinks() {
		return MetaIssue{}, false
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
			directory := linkOccur{target: v, isRelative: isRelativePath(v)}
			if isLinkEscaping(srcPath, directory) ||
				directoryMetaValueExists(diskResolver, resolveToVaultRelative(srcPath, directory)) {
				return MetaIssue{}, false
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
		return MetaIssue{}, false
	}
	if resolved == "" {
		issue.Reason = ReasonNotFound
		return issue, true
	}
	return MetaIssue{}, false
}

func directoryMetaValueExists(diskResolver *vaultDiskPathResolver, resolved logicalPath) bool {
	diskPath, err := diskResolver.existingPath(resolved)
	if err != nil {
		return false
	}
	info, err := disk.Stat(diskPath)
	return err == nil && info.IsDir()
}
