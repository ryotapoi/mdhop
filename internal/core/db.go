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
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

// Register before any connection opens; modernc applies it to all new connections.
func init() {
	sqlite.MustRegisterCollationUtf8("mdhop_sort", compareSortValues)
}

type dbExecer interface {
	Exec(query string, args ...any) (sql.Result, error)
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
}

const (
	dbFileName                 = "index.sqlite"
	indexInterpretationVersion = 30
	firstWikilinkModeVersion   = 21
)

var (
	tagLinkTypes                 = linkmodel.Where(linkmodel.LinkType.IsTag)
	wikiLinkTypes                = linkmodel.Where(linkmodel.LinkType.IsWikilink)
	wikiBasenameLinkTypes        = linkmodel.Where(linkmodel.LinkType.UsesWikiBasename)
	markdownDestinationLinkTypes = linkmodel.Where(linkmodel.LinkType.UsesMarkdownDestination)
	guardedPathLinkTypes         = linkmodel.Where(func(kind linkmodel.LinkType) bool {
		return kind.PathChecked() && !kind.Rewritable()
	})
)

func tagLinkTypeSQLIn(alias string) (string, []any) {
	return linkTypeSQLIn(alias, tagLinkTypes)
}

func linkTypeSQLIn(alias string, linkTypes []linkmodel.LinkType) (string, []any) {
	placeholders := make([]string, len(linkTypes))
	args := make([]any, len(linkTypes))
	for i, linkType := range linkTypes {
		placeholders[i] = "?"
		args[i] = linkType.String()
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

func openDBAt(path indexfs.Path) (*sql.DB, error) {
	return openDBWithAccess(path.Disk(), sqliteCreate)
}

func openStagedIndex(path indexfs.Path) (*sql.DB, error) {
	return openDBWithAccess(path.Disk(), sqliteReadWrite)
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

func openWriteIndexAt(path indexfs.Path) (*sql.DB, error) {
	dbp := path.Disk()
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
	return openReadIndexAt(indexFiles.dbPath.Disk())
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

func checkIndex(db dbExecer, dbPath disk.Path) (linkmodel.WikilinkMode, error) {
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

func initSchema(db *sql.DB, mode linkmodel.WikilinkMode) error {
	var bodyTypes []string
	for _, kind := range linkmodel.Where(linkmodel.LinkType.Body) {
		bodyTypes = append(bodyTypes, "'"+strings.ReplaceAll(kind.String(), "'", "''")+"'")
	}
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
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS edges (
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
			CHECK(frontmatter_key IS NULL OR (frontmatter_key <> '' AND link_type NOT IN (%s))),
			FOREIGN KEY(source_id) REFERENCES nodes(id),
			FOREIGN KEY(target_id) REFERENCES nodes(id)
		);`, strings.Join(bodyTypes, ",")),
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
func upsertNode(db dbExecer, key vaultpath.NodeKey, typ linkmodel.NodeType, name, path string, signature fileSignature, lines *int) (int64, error) {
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
	return upsertNode(db, vaultpath.Normalize(path).NoteKey(), linkmodel.NodeTypeNote, name, path, signature, &lines)
}

func upsertAsset(db dbExecer, path, name string, signature fileSignature) (int64, error) {
	return upsertNode(db, vaultpath.Normalize(path).AssetKey(), linkmodel.NodeTypeAsset, name, path, signature, nil)
}

func upsertPhantom(db dbExecer, name string) (int64, error) {
	return upsertNamedNode(db, vaultpath.PhantomName(name), linkmodel.NodeTypePhantom, name)
}

func upsertTag(db dbExecer, name string) (int64, error) {
	return upsertNamedNode(db, vaultpath.TagName(name), linkmodel.NodeTypeTag, name)
}

func upsertNamedNode(db dbExecer, key vaultpath.NamedNodeKey, nodeType linkmodel.NodeType, name string) (int64, error) {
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
		sortValue, storedType, warning := normalizeMetaEntry(path, entry, metaCfg)
		if warning != "" {
			warnings = append(warnings, warning)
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
	if link.FrontmatterKey() != "" {
		key = link.FrontmatterKey()
	}
	var reference any
	if link.ReferenceTarget() != "" {
		reference = link.ReferenceTarget()
	}
	_, err := db.Exec(
		`INSERT INTO edges (source_id, target_id, link_type, raw_link, wiki_syntax, frontmatter_key, reference_target, subpath, line_start, line_end, in_table)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sourceID, targetID, link.LinkType().String(), link.RawLink(), link.WikiSyntax(), key, reference, subpath, link.LineStart(), link.LineEnd(), link.InTable(),
	)
	return err
}

func getNodeID(db dbExecer, nodeKey vaultpath.NodeKey) (int64, error) {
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
		// Delete meta entries (phantoms have no frontmatter).
		if err := deleteMetaByNode(tx, nodeID); err != nil {
			return false, err
		}

		pk := vaultpath.PhantomName(name)
		var existingPhantomID int64
		err := tx.QueryRow("SELECT id FROM nodes WHERE node_key = ?", pk).Scan(&existingPhantomID)
		if err == nil {
			if _, err := tx.Exec("UPDATE edges SET target_id = ? WHERE target_id = ?", existingPhantomID, nodeID); err != nil {
				return false, err
			}
			if _, err := tx.Exec("DELETE FROM nodes WHERE id = ?", nodeID); err != nil {
				return false, err
			}
		} else if errors.Is(err, sql.ErrNoRows) {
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
	_, err := tx.Exec("DELETE FROM nodes WHERE type IN (?,?) AND id NOT IN (SELECT DISTINCT target_id FROM edges)", linkmodel.NodeTypeTag, linkmodel.NodeTypePhantom)
	return err
}

// listDirNodesByType returns vault-relative paths of all registered nodes of
// the given type under the given case-sensitive, literal directory prefix.
func listDirNodesByType(db dbExecer, dirPrefix string, nodeType linkmodel.NodeType) ([]string, error) {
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
