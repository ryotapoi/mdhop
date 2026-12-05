package main

import (
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

var validStatsFieldsCLI = map[string]bool{
	core.FieldStatsNotesTotal:    true,
	core.FieldStatsNotesExists:   true,
	core.FieldStatsEdgesTotal:    true,
	core.FieldStatsTagsTotal:     true,
	core.FieldStatsPhantomsTotal: true,
	core.FieldStatsAssetsTotal:   true,
	core.FieldStatsWikilinkMode:  true,
}

func printStatsJSON(w io.Writer, r *core.StatsResult, fields []string) error {
	return encodeJSON(w, outputFieldsMap(statsOutputFields(r, fields, true)))
}

func printStatsText(w io.Writer, r *core.StatsResult, fields []string) error {
	return printOutputFieldsText(w, statsOutputFields(r, fields, len(fields) > 0))
}

func statsOutputFields(r *core.StatsResult, fields []string, includeMode bool) []outputField {
	show := fieldSet(fields, validStatsFieldsCLI)
	var out []outputField
	for _, f := range []outputField{
		{core.FieldStatsNotesTotal, r.NotesTotal},
		{core.FieldStatsNotesExists, r.NotesExists},
		{core.FieldStatsEdgesTotal, r.EdgesTotal},
		{core.FieldStatsTagsTotal, r.TagsTotal},
		{core.FieldStatsPhantomsTotal, r.PhantomsTotal},
		{core.FieldStatsAssetsTotal, r.AssetsTotal},
	} {
		if show[f.name] {
			out = append(out, f)
		}
	}
	if includeMode && show[core.FieldStatsWikilinkMode] {
		out = append(out, outputField{core.FieldStatsWikilinkMode, r.WikilinkMode})
	}
	return out
}
