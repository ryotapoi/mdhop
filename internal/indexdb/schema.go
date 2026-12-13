package indexdb

import (
	"fmt"
	"strings"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func InitSchema(db Writer, mode linkmodel.WikilinkMode) error {
	var bodyTypes []string
	for _, kind := range linkmodel.Where(linkmodel.LinkType.Body) {
		bodyTypes = append(bodyTypes, enumLiteral(kind.String()))
	}
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS nearest_path_spellings (path TEXT PRIMARY KEY NOT NULL, spelling TEXT NOT NULL);`,
		`CREATE TABLE IF NOT EXISTS index_settings (id INTEGER PRIMARY KEY CHECK(id=1), wikilink_mode TEXT NOT NULL CHECK(` + wikilinkModeSet + `));`,
		`CREATE TABLE IF NOT EXISTS build_state (id INTEGER PRIMARY KEY CHECK(id=1), fingerprint TEXT NOT NULL);`,
		`CREATE TABLE IF NOT EXISTS build_files (path TEXT PRIMARY KEY, kind TEXT NOT NULL, link_count INTEGER NOT NULL, warnings TEXT NOT NULL);`,
		`CREATE TABLE IF NOT EXISTS build_links (source_path TEXT NOT NULL, ordinal INTEGER NOT NULL, dependency TEXT NOT NULL, link TEXT NOT NULL, PRIMARY KEY(source_path, ordinal));`,
		`CREATE INDEX IF NOT EXISTS idx_build_links_dependency ON build_links(dependency);`,
		fmt.Sprintf("PRAGMA user_version = %d", InterpretationVersion),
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
			CHECK(frontmatter_key IS NULL OR (frontmatter_key <> '' AND %s)),
			FOREIGN KEY(source_id) REFERENCES nodes(id),
			FOREIGN KEY(target_id) REFERENCES nodes(id)
		);`, NotIn("link_type", strings.Join(bodyTypes, ","))),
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
