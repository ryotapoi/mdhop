package core

import (
	"errors"
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

const dbFileName = "index.sqlite"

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
	return indexdb.LinkTypeIn(alias, tagLinkTypes)
}

func openReadIndex(vaultPath string, locations ...Locations) (*indexdb.Reader, func(), error) {
	indexFiles, err := resolveIndexFiles(vaultPath, locations...)
	if err != nil {
		return nil, nil, err
	}
	return openReadIndexAt(indexFiles.dbPath.Disk())
}

func openReadIndexAt(dbp disk.Path) (*indexdb.Reader, func(), error) {
	reader, err := indexdb.OpenRead(dbp, beforeIndexOpen)
	if err != nil {
		return nil, nil, err
	}
	return reader, reader.Close, nil
}

type fileSignature struct {
	mtimeNS int64
	size    int64
}

func signatureOf(info os.FileInfo) fileSignature {
	return fileSignature{mtimeNS: info.ModTime().UnixNano(), size: info.Size()}
}

func indexedFileSignature(db indexdb.Querier, nodeID int64) (fileSignature, error) {
	var signature fileSignature
	err := db.QueryRow("SELECT mtime_ns, size FROM nodes WHERE id = ?", nodeID).
		Scan(&signature.mtimeNS, &signature.size)
	return signature, err
}

// upsertNode inserts or updates a node. lines holds the note line count for
// note nodes; it is nil for assets and phantoms, which have no line count.
func upsertNode(db indexdb.Writer, key vaultpath.NodeKey, typ linkmodel.NodeType, name, path string, signature fileSignature, lines *int) (int64, error) {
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

func upsertNote(db indexdb.Writer, path, name string, signature fileSignature, lines int) (int64, error) {
	return upsertNode(db, vaultpath.Normalize(path).NoteKey(), linkmodel.NodeTypeNote, name, path, signature, &lines)
}

func upsertAsset(db indexdb.Writer, path, name string, signature fileSignature) (int64, error) {
	return upsertNode(db, vaultpath.Normalize(path).AssetKey(), linkmodel.NodeTypeAsset, name, path, signature, nil)
}

func upsertPhantom(db indexdb.Writer, name string) (int64, error) {
	return upsertNamedNode(db, vaultpath.PhantomName(name), linkmodel.NodeTypePhantom, name)
}

func upsertTag(db indexdb.Writer, name string) (int64, error) {
	return upsertNamedNode(db, vaultpath.TagName(name), linkmodel.NodeTypeTag, name)
}

func upsertNamedNode(db indexdb.Writer, key vaultpath.NamedNodeKey, nodeType linkmodel.NodeType, name string) (int64, error) {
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
func insertMetaEntries(db indexdb.Writer, nodeID int64, path string, entries []FrontmatterEntry, metaCfg MetaConfig) ([]string, error) {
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

func insertMeta(db indexdb.Writer, nodeID int64, key, value string, line int, sortValue, valueType string) error {
	_, err := db.Exec(
		`INSERT INTO meta (node_id, key, value, line, sort_value, value_type)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		nodeID, key, value, line, storedSortValue(sortValue, valueType), valueType,
	)
	return err
}

func deleteMetaByNode(db indexdb.Writer, nodeID int64) error {
	_, err := db.Exec("DELETE FROM meta WHERE node_id = ?", nodeID)
	return err
}

func queryMetaByNode(db indexdb.Querier, nodeID int64) ([]MetaRow, error) {
	return scanMetaRows(db.Query(indexdb.MetaRowsByNode+indexdb.MetaRowsOrder, nodeID))
}

func scanMetaRows(rows *indexdb.Rows, err error) ([]MetaRow, error) {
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

func insertEdge(db indexdb.Writer, source, target resolvedNodeID, link linkOccur, subpath string) error {
	if source.value == 0 || target.value == 0 {
		return fmt.Errorf("cannot index an edge without source and target node IDs")
	}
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
		source.value, target.value, link.LinkType().String(), link.RawLink(), link.WikiSyntax(), key, reference, subpath, link.LineStart(), link.LineEnd(), link.InTable(),
	)
	return err
}

func getNodeID(db indexdb.Querier, nodeKey vaultpath.NodeKey) (int64, error) {
	var id int64
	row := db.QueryRow("SELECT id FROM nodes WHERE node_key = ?", nodeKey)
	if err := row.Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

// removeOrPhantomize deletes or converts a node after the batch's outgoing
// edges have been removed.
func removeOrPhantomize(tx indexdb.Writer, nodeID int64, name string) (phantomized bool, err error) {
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
		} else if errors.Is(err, indexdb.ErrNoRows) {
			// Clear lines too: phantoms have no line count.
			if _, err := tx.Exec(
				"UPDATE nodes SET type="+indexdb.PhantomType+", node_key=?, path=NULL, exists_flag=0, mtime_ns=NULL, size=NULL, lines=NULL WHERE id=?",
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
func cleanupOrphanedNodes(tx indexdb.Writer) error {
	_, err := tx.Exec("DELETE FROM nodes WHERE "+indexdb.In("type", "?,?")+" AND "+indexdb.NotIn("id", "SELECT DISTINCT target_id FROM edges"), linkmodel.NodeTypeTag, linkmodel.NodeTypePhantom)
	return err
}

// listDirNodesByType returns vault-relative paths of all registered nodes of
// the given type under the given case-sensitive, literal directory prefix.
func listDirNodesByType(db indexdb.Querier, dirPrefix string, nodeType linkmodel.NodeType) ([]string, error) {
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
