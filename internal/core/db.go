package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"

	"strings"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/ryotapoi/mdhop/internal/disk"
)

// Register before any connection opens; modernc applies it to all new connections.
func init() {
	sqlite.MustRegisterCollationUtf8("mdhop_sort", compareSortValues)
}

// dbExecer abstracts *sql.DB and *sql.Tx for shared upsert/query functions.
type dbExecer interface {
	Exec(query string, args ...any) (sql.Result, error)
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
}

const (
	dataDirName                = ".mdhop"
	dbFileName                 = "index.sqlite"
	indexInterpretationVersion = 28
	firstWikilinkModeVersion   = 21
)

// NodeType is the value set of the `nodes.type` column. Go code uses these
// constants for comparisons and assignments, and some SQL predicates bind
// them as arguments. Other SQL statements still use string literals, so
// changing a type value also requires checking those statements.
type NodeType string

const (
	NodeTypeNote    NodeType = "note"
	NodeTypeAsset   NodeType = "asset"
	NodeTypePhantom NodeType = "phantom"
	NodeTypeTag     NodeType = "tag"
)

// LinkType is the value set of the `edges.link_type` column. SQL predicates
// may bind these constants as arguments; other statements still use literals.
type LinkType string

const (
	LinkTypeWikilink            LinkType = "wikilink"
	LinkTypeMarkdown            LinkType = "markdown"
	LinkTypeMarkdownReference   LinkType = "markdown_reference"
	LinkTypeTag                 LinkType = "tag"
	LinkTypeFrontmatter         LinkType = "frontmatter"
	LinkTypeFrontmatterWikilink LinkType = "frontmatter_wikilink"
	LinkTypeFrontmatterPath     LinkType = "frontmatter_path"
)

var tagLinkTypes = []LinkType{LinkTypeTag, LinkTypeFrontmatter}

func isTagLinkType(linkType LinkType) bool {
	for _, tagLinkType := range tagLinkTypes {
		if linkType == tagLinkType {
			return true
		}
	}
	return false
}

func tagLinkTypeSQLIn(alias string) (string, []any) {
	return linkTypeSQLIn(alias, tagLinkTypes)
}

func linkTypeSQLIn(alias string, linkTypes []LinkType) (string, []any) {
	placeholders := make([]string, len(linkTypes))
	args := make([]any, len(linkTypes))
	for i, linkType := range linkTypes {
		placeholders[i] = "?"
		args[i] = string(linkType)
	}
	return alias + " IN (" + strings.Join(placeholders, ", ") + ")", args
}

type sqliteAccess string

const (
	sqliteCreate    sqliteAccess = "rwc"
	sqliteReadWrite sqliteAccess = "rw"
	sqliteReadOnly  sqliteAccess = "ro"
)

func existingSQLiteAccess(readOnly bool) sqliteAccess {
	if readOnly {
		return sqliteReadOnly
	}
	return sqliteReadWrite
}

func openDBAt(path disk.Path) (*sql.DB, error) {
	return openDBWithAccess(path, sqliteCreate)
}

func openDBWithAccess(path disk.Path, access sqliteAccess) (*sql.DB, error) {
	uri, err := indexSQLiteURI(path, access)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return nil, err
	}
	// Retain the same physical connection across build's atomic replacement.
	// Idle connections never expire; opening more would mix index generations.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return db, nil
}

func indexSQLiteURI(path disk.Path, access sqliteAccess) (string, error) {
	absolute, err := disk.Abs(path)
	if err != nil {
		return "", err
	}
	params := url.Values{"_pragma": {"busy_timeout(5000)"}, "mode": {string(access)}}
	uri := url.URL{Scheme: "file", Path: string(absolute), RawQuery: params.Encode()}
	return uri.String(), nil
}

func openWriteIndexAt(dbp disk.Path) (*sql.DB, error) {
	db, err := openExistingIndex(dbp)
	if err != nil {
		return nil, err
	}
	if _, err := checkIndex(db, dbp); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func openReadIndex(vaultPath string, locations ...Locations) (*sql.Tx, func(), error) {
	indexFiles, err := resolveIndexFiles(vaultPath, locations...)
	if err != nil {
		return nil, nil, err
	}
	return openReadIndexAt(indexFiles.dbPath)
}

func openReadIndexAt(dbp disk.Path) (*sql.Tx, func(), error) {
	return openReadIndexWithAccess(dbp, false)
}

func openReadIndexWithAccess(dbp disk.Path, readOnly bool) (*sql.Tx, func(), error) {
	db, err := openExistingIndexWithAccess(dbp, readOnly)
	if err != nil {
		return nil, nil, err
	}
	tx, err := db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		db.Close()
		return nil, nil, classifyIndexOpenError(dbp, err)
	}
	closeIndex := func() {
		tx.Rollback()
		db.Close()
	}
	if _, err := checkIndex(tx, dbp); err != nil {
		closeIndex()
		return nil, nil, err
	}
	return tx, closeIndex, nil
}

func openExistingIndex(dbp disk.Path) (*sql.DB, error) {
	return openExistingIndexWithAccess(dbp, false)
}

func openExistingIndexWithAccess(dbp disk.Path, readOnly bool) (*sql.DB, error) {
	if err := requireExistingIndex(dbp); err != nil {
		return nil, err
	}
	if err := checkIndexBeforeRecovery(dbp, false); err != nil {
		return nil, classifyIndexOpenError(dbp, err)
	}
	replayPoint("index-version")
	return openDBWithAccess(dbp, existingSQLiteAccess(readOnly))
}

func requireExistingIndex(dbp disk.Path) error {
	if _, err := disk.Stat(dbp); errors.Is(err, os.ErrNotExist) {
		return indexRebuildError{fmt.Errorf("%w: run 'mdhop build' first", ErrIndexNotFound)}
	}
	return nil
}

func classifyIndexOpenError(path disk.Path, err error) error {
	var sqliteErr *sqlite.Error
	if errors.Is(err, os.ErrNotExist) ||
		(errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_CANTOPEN) {
		if missing := requireExistingIndex(path); missing != nil {
			return missing
		}
	}
	return err
}

func checkIndex(db dbExecer, dbPath disk.Path) (WikilinkMode, error) {
	const interpretationMessage = "index interpretation requires rebuild: run 'mdhop build' first"
	version, err := indexVersion(db)
	if err != nil {
		if dbPath != "" {
			err = classifyIndexOpenError(dbPath, err)
		}
		if isSQLiteBusy(err) || errors.Is(err, ErrIndexTooNew) || errors.Is(err, ErrIndexNotFound) {
			return "", err
		}
		return "", errors.New(interpretationMessage)
	}
	if version != indexInterpretationVersion {
		return "", indexRebuildError{errors.New(interpretationMessage)}
	}
	err = checkIndexSchema(db)
	if err != nil && !isSQLiteBusy(err) {
		return "", fmt.Errorf("index schema requires rebuild: run 'mdhop build' first: %w", err)
	}
	if err != nil {
		return "", err
	}
	return indexWikilinkMode(db, version)
}

func checkIndexSchema(db dbExecer) error {
	_, err := db.Exec("SELECT reference_target, in_table, wiki_syntax, mtime_ns, size FROM edges, nodes LIMIT 0")
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_ERROR {
		return indexRebuildError{err}
	}
	return err
}

type fileSignature struct {
	mtimeNS int64
	size    int64
}

func signatureOf(info os.FileInfo) fileSignature {
	return fileSignature{mtimeNS: info.ModTime().UnixNano(), size: info.Size()}
}

func indexedFileSignature(db dbExecer, nodeID int64) (fileSignature, error) {
	var signature fileSignature
	err := db.QueryRow("SELECT mtime_ns, size FROM nodes WHERE id = ?", nodeID).
		Scan(&signature.mtimeNS, &signature.size)
	return signature, err
}

func isSQLiteBusy(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_BUSY
}

func initSchema(db *sql.DB, mode WikilinkMode) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS nearest_path_spellings (path TEXT PRIMARY KEY NOT NULL, spelling TEXT NOT NULL);`,
		`CREATE TABLE IF NOT EXISTS index_settings (id INTEGER PRIMARY KEY CHECK(id=1), wikilink_mode TEXT NOT NULL CHECK(wikilink_mode IN ('strict','nearest','off')));`,
		`CREATE TABLE IF NOT EXISTS build_state (id INTEGER PRIMARY KEY CHECK(id=1), fingerprint TEXT NOT NULL);`,
		`CREATE TABLE IF NOT EXISTS build_files (path TEXT PRIMARY KEY, kind TEXT NOT NULL, link_count INTEGER NOT NULL, warnings TEXT NOT NULL);`,
		`CREATE TABLE IF NOT EXISTS build_links (source_path TEXT NOT NULL, ordinal INTEGER NOT NULL, dependency TEXT NOT NULL, link TEXT NOT NULL, PRIMARY KEY(source_path, ordinal));`,
		`CREATE INDEX IF NOT EXISTS idx_build_links_dependency ON build_links(dependency);`,
		fmt.Sprintf("PRAGMA user_version = %d", indexInterpretationVersion),
		`CREATE TABLE IF NOT EXISTS nodes (
			id          INTEGER PRIMARY KEY,
			node_key    TEXT NOT NULL UNIQUE,
			type        TEXT NOT NULL,
			name        TEXT NOT NULL,
			path        TEXT,
			exists_flag INTEGER NOT NULL DEFAULT 1,
			mtime_ns    INTEGER,
			size        INTEGER,
			mtime       INTEGER GENERATED ALWAYS AS (mtime_ns / 1000000000 - (mtime_ns % 1000000000 < 0)) VIRTUAL,
			lines       INTEGER
		);`,
		`CREATE INDEX IF NOT EXISTS idx_nodes_type_name ON nodes(type, name);`,
		`CREATE INDEX IF NOT EXISTS idx_nodes_path ON nodes(path);`,
		`CREATE TABLE IF NOT EXISTS edges (
			id              INTEGER PRIMARY KEY,
			source_id       INTEGER NOT NULL,
			target_id       INTEGER NOT NULL,
			link_type       TEXT NOT NULL,
			raw_link        TEXT NOT NULL,
			wiki_syntax     TEXT NOT NULL DEFAULT '',
			frontmatter_key TEXT,
			reference_target TEXT,
			in_table INTEGER NOT NULL DEFAULT 0,
			subpath         TEXT,
			line_start      INTEGER,
			line_end        INTEGER,
			FOREIGN KEY(source_id) REFERENCES nodes(id),
			FOREIGN KEY(target_id) REFERENCES nodes(id)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_edges_source ON edges(source_id);`,
		`CREATE INDEX IF NOT EXISTS idx_edges_target ON edges(target_id);`,
		`CREATE INDEX IF NOT EXISTS idx_edges_source_target ON edges(source_id, target_id);`,
		`CREATE TABLE IF NOT EXISTS meta (
			id         INTEGER PRIMARY KEY,
			node_id    INTEGER NOT NULL,
			key        TEXT NOT NULL,
			value      TEXT NOT NULL,
			line       INTEGER NOT NULL,
			sort_value TEXT COLLATE mdhop_sort,
			value_type TEXT,
			FOREIGN KEY(node_id) REFERENCES nodes(id)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_meta_node_id ON meta(node_id);`,
		`CREATE INDEX IF NOT EXISTS idx_meta_key_sort_value ON meta(key, sort_value);`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	_, err := db.Exec("INSERT INTO index_settings(id,wikilink_mode) VALUES(1,?)", mode)
	return err
}

// upsertNode inserts or updates a node. lines holds the note line count for
// note nodes; it is nil for assets and phantoms, which have no line count.
func upsertNode(db dbExecer, key string, typ NodeType, name, path string, signature fileSignature, lines *int) (int64, error) {
	var id int64
	err := db.QueryRow(
		`INSERT INTO nodes (node_key, type, name, path, exists_flag, mtime_ns, size, lines)
		 VALUES (?, ?, ?, ?, 1, ?, ?, ?)
		 ON CONFLICT(node_key) DO UPDATE SET
		   name=excluded.name,
		   path=excluded.path,
		   exists_flag=excluded.exists_flag,
		   mtime_ns=excluded.mtime_ns,
		   size=excluded.size,
		   lines=excluded.lines
		 RETURNING id`,
		key, typ, name, path, signature.mtimeNS, signature.size, lines,
	).Scan(&id)
	return id, err
}

func upsertNote(db dbExecer, path, name string, signature fileSignature, lines int) (int64, error) {
	return upsertNode(db, noteKey(path), NodeTypeNote, name, path, signature, &lines)
}

func upsertAsset(db dbExecer, path, name string, signature fileSignature) (int64, error) {
	return upsertNode(db, assetKey(path), NodeTypeAsset, name, path, signature, nil)
}

func noteKey(path string) string {
	return fmt.Sprintf("note:path:%s", NormalizePath(path))
}

func assetKey(path string) string {
	return fmt.Sprintf("asset:path:%s", NormalizePath(path))
}

func tagKey(name string) string {
	return fmt.Sprintf("tag:name:%s", matchKey(name))
}

func phantomKey(name string) string {
	return fmt.Sprintf("phantom:name:%s", matchKey(name))
}

func upsertPhantom(db dbExecer, name string) (int64, error) {
	return upsertNamedNode(db, phantomKey(name), NodeTypePhantom, name)
}

// upsertTag inserts a tag node. The name column keeps its original case; only
// node_key is lowercased (via tagKey). Callers comparing n.name must use
// LOWER(n.name) or strings.ToLower because the stored name retains case.
func upsertTag(db dbExecer, name string) (int64, error) {
	return upsertNamedNode(db, tagKey(name), NodeTypeTag, name)
}

func upsertNamedNode(db dbExecer, key string, nodeType NodeType, name string) (int64, error) {
	var id int64
	err := db.QueryRow(
		`INSERT INTO nodes (node_key, type, name, path, exists_flag)
		 VALUES (?, ?, ?, NULL, 0)
		 ON CONFLICT(node_key) DO UPDATE SET node_key=excluded.node_key
		 RETURNING id`,
		key, nodeType, name,
	).Scan(&id)
	return id, err
}

// MetaRow represents a row in the meta table (frontmatter key-value pair).
type MetaRow struct {
	Key       string
	Value     string
	SortValue string
	ValueType string
}

// insertMetaEntries inserts all frontmatter entries for a node, applying type
// normalization from metaCfg. Returns warnings for values that fail normalization.
func insertMetaEntries(db dbExecer, nodeID int64, path string, entries []FrontmatterEntry, metaCfg MetaConfig) ([]string, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	var warnings []string
	for _, entry := range entries {
		typeInfo, _ := metaCfg.LookupType(entry.Key)
		sortValue, warning := NormalizeSortValue(entry.Value, typeInfo)
		storedType := string(typeInfo.Name)
		if warning != "" {
			warnings = append(warnings, fmt.Sprintf("%s:%d: %s (key=%s)", path, entry.Line, warning, entry.Key))
			storedType = string(MetaTypeString)
		}
		if err := insertMeta(db, nodeID, entry.Key, entry.Value, entry.Line, sortValue, storedType); err != nil {
			return nil, err
		}
	}
	return warnings, nil
}

func insertMeta(db dbExecer, nodeID int64, key, value string, line int, sortValue, valueType string) error {
	_, err := db.Exec(
		`INSERT INTO meta (node_id, key, value, line, sort_value, value_type)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		nodeID, key, value, line, storedSortValue(sortValue, valueType), valueType,
	)
	return err
}

func deleteMetaByNode(db dbExecer, nodeID int64) error {
	_, err := db.Exec("DELETE FROM meta WHERE node_id = ?", nodeID)
	return err
}

const metaRowsByNode = `SELECT key, value, COALESCE(sort_value,''), COALESCE(value_type,'') FROM meta WHERE node_id = ?`
const metaRowsOrder = " ORDER BY key, value"

func queryMetaByNode(db dbExecer, nodeID int64) ([]MetaRow, error) {
	return scanMetaRows(db.Query(metaRowsByNode+metaRowsOrder, nodeID))
}

func scanMetaRows(rows *sql.Rows, err error) ([]MetaRow, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []MetaRow
	for rows.Next() {
		var r MetaRow
		if err := rows.Scan(&r.Key, &r.Value, &r.SortValue, &r.ValueType); err != nil {
			return nil, err
		}
		if len(r.SortValue) >= 2 {
			r.SortValue = r.SortValue[2:]
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

func insertEdge(db dbExecer, sourceID, targetID int64, link linkOccur, subpath string) error {
	var key any
	if link.frontmatterKey != "" {
		key = link.frontmatterKey
	}
	var reference any
	if link.referenceTarget != "" {
		reference = link.referenceTarget
	}
	_, err := db.Exec(
		`INSERT INTO edges (source_id, target_id, link_type, raw_link, wiki_syntax, frontmatter_key, reference_target, subpath, line_start, line_end, in_table)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sourceID, targetID, string(link.linkType), link.rawLink, link.wikiSyntax, key, reference, subpath, link.lineStart, link.lineEnd, link.inTable,
	)
	return err
}

func getNodeID(db dbExecer, nodeKey string) (int64, error) {
	var id int64
	row := db.QueryRow("SELECT id FROM nodes WHERE node_key = ?", nodeKey)
	if err := row.Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

// removeOrPhantomize deletes or converts a node after the batch's outgoing
// edges have been removed.
func removeOrPhantomize(tx dbExecer, nodeID int64, name string) (phantomized bool, err error) {
	var incomingCount int
	if err := tx.QueryRow("SELECT COUNT(*) FROM edges WHERE target_id = ?", nodeID).Scan(&incomingCount); err != nil {
		return false, err
	}

	if incomingCount > 0 {
		// Phantom conversion: has incoming references.
		// Delete meta entries (phantoms have no frontmatter).
		if err := deleteMetaByNode(tx, nodeID); err != nil {
			return false, err
		}

		// Check if a phantom with the same name already exists.
		pk := phantomKey(name)
		var existingPhantomID int64
		err := tx.QueryRow("SELECT id FROM nodes WHERE node_key = ?", pk).Scan(&existingPhantomID)
		if err == nil {
			// Existing phantom found: reassign incoming edges and delete the note node.
			if _, err := tx.Exec("UPDATE edges SET target_id = ? WHERE target_id = ?", existingPhantomID, nodeID); err != nil {
				return false, err
			}
			if _, err := tx.Exec("DELETE FROM nodes WHERE id = ?", nodeID); err != nil {
				return false, err
			}
		} else if errors.Is(err, sql.ErrNoRows) {
			// No existing phantom: convert note to phantom in-place.
			// Clear lines too: phantoms have no line count.
			if _, err := tx.Exec(
				"UPDATE nodes SET type='phantom', node_key=?, path=NULL, exists_flag=0, mtime_ns=NULL, size=NULL, lines=NULL WHERE id=?",
				pk, nodeID,
			); err != nil {
				return false, err
			}
		} else {
			return false, err
		}
		return true, nil
	}

	// Complete deletion: no incoming references.
	if err := deleteMetaByNode(tx, nodeID); err != nil {
		return false, err
	}
	if _, err := tx.Exec("DELETE FROM nodes WHERE id = ?", nodeID); err != nil {
		return false, err
	}
	return false, nil
}

// Assets registered by build must survive without incoming edges.
func cleanupOrphanedNodes(tx dbExecer) error {
	_, err := tx.Exec("DELETE FROM nodes WHERE type IN (?,?) AND id NOT IN (SELECT DISTINCT target_id FROM edges)", NodeTypeTag, NodeTypePhantom)
	return err
}

// listDirNodesByType returns vault-relative paths of all registered nodes of
// the given type under the given case-sensitive, literal directory prefix.
func listDirNodesByType(db dbExecer, dirPrefix string, nodeType NodeType) ([]string, error) {
	rows, err := db.Query(
		`SELECT path FROM nodes WHERE type=? AND exists_flag=1 AND instr(path, ?) = 1`,
		nodeType, dirPrefix+"/",
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, rows.Err()
}
