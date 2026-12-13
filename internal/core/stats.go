package core

import (
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

type StatsOptions struct {
	Fields []string // nil/empty = all
}

// Stats field names accepted by StatsOptions.Fields and the stats --fields
// CLI flag.
const (
	FieldStatsNotesTotal    = "notes_total"
	FieldStatsNotesExists   = "notes_exists"
	FieldStatsEdgesTotal    = "edges_total"
	FieldStatsTagsTotal     = "tags_total"
	FieldStatsPhantomsTotal = "phantoms_total"
	FieldStatsAssetsTotal   = "assets_total"
	FieldStatsWikilinkMode  = "wikilink_mode"
)

type StatsResult struct {
	NotesTotal    int
	NotesExists   int
	EdgesTotal    int
	TagsTotal     int
	PhantomsTotal int
	AssetsTotal   int
	WikilinkMode  linkmodel.WikilinkMode
}

func Stats(vaultPath string, opts StatsOptions, locations ...Locations) (*StatsResult, error) {
	tx, closeIndex, err := openReadIndex(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer closeIndex()

	result := &StatsResult{}
	if isFieldActive(FieldStatsWikilinkMode, opts.Fields) {
		result.WikilinkMode, err = indexdb.WikilinkMode(tx)
		if err != nil {
			return nil, err
		}
	}

	if isFieldActive(FieldStatsNotesTotal, opts.Fields) {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM nodes WHERE type=?`, linkmodel.NodeTypeNote).Scan(&result.NotesTotal); err != nil {
			return nil, err
		}
	}

	if isFieldActive(FieldStatsNotesExists, opts.Fields) {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM nodes WHERE type=? AND exists_flag=1`, linkmodel.NodeTypeNote).Scan(&result.NotesExists); err != nil {
			return nil, err
		}
	}

	if isFieldActive(FieldStatsEdgesTotal, opts.Fields) {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM edges`).Scan(&result.EdgesTotal); err != nil {
			return nil, err
		}
	}

	if isFieldActive(FieldStatsTagsTotal, opts.Fields) {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM nodes WHERE type=?`, linkmodel.NodeTypeTag).Scan(&result.TagsTotal); err != nil {
			return nil, err
		}
	}

	if isFieldActive(FieldStatsPhantomsTotal, opts.Fields) {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM nodes WHERE type=?`, linkmodel.NodeTypePhantom).Scan(&result.PhantomsTotal); err != nil {
			return nil, err
		}
	}

	if isFieldActive(FieldStatsAssetsTotal, opts.Fields) {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM nodes WHERE type=?`, linkmodel.NodeTypeAsset).Scan(&result.AssetsTotal); err != nil {
			return nil, err
		}
	}

	return result, nil
}
