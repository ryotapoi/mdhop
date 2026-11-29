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
}

func printStatsJSON(w io.Writer, r *core.StatsResult, fields []string) error {
	return encodeJSON(w, outputFieldsMap(statsOutputFields(r, fields)))
}

func printStatsText(w io.Writer, r *core.StatsResult, fields []string) error {
	return printOutputFieldsText(w, statsOutputFields(r, fields))
}

func statsOutputFields(r *core.StatsResult, fields []string) []outputField {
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
	return out
}
