package main

import (
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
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

type statsOutput struct {
	AssetsTotal   selection[int]                    `json:"assets_total,omitzero"`
	EdgesTotal    selection[int]                    `json:"edges_total,omitzero"`
	NotesExists   selection[int]                    `json:"notes_exists,omitzero"`
	NotesTotal    selection[int]                    `json:"notes_total,omitzero"`
	PhantomsTotal selection[int]                    `json:"phantoms_total,omitzero"`
	TagsTotal     selection[int]                    `json:"tags_total,omitzero"`
	WikilinkMode  selection[linkmodel.WikilinkMode] `json:"wikilink_mode,omitzero"`
}

func printStatsJSON(w io.Writer, r *core.StatsResult, fields []string) error {
	return encodeJSON(w, statsOutputFields(r, fields, true))
}

func printStatsText(w *textErrorWriter, r *core.StatsResult, fields []string) error {
	out := statsOutputFields(r, fields, len(fields) > 0)

	printOutputFieldText(w, core.FieldStatsNotesTotal, out.NotesTotal)
	printOutputFieldText(w, core.FieldStatsNotesExists, out.NotesExists)
	printOutputFieldText(w, core.FieldStatsEdgesTotal, out.EdgesTotal)
	printOutputFieldText(w, core.FieldStatsTagsTotal, out.TagsTotal)
	printOutputFieldText(w, core.FieldStatsPhantomsTotal, out.PhantomsTotal)
	printOutputFieldText(w, core.FieldStatsAssetsTotal, out.AssetsTotal)
	printOutputFieldText(w, core.FieldStatsWikilinkMode, out.WikilinkMode)
	return w.err
}

func statsOutputFields(r *core.StatsResult, fields []string, includeMode bool) statsOutput {
	show := fieldSet(fields, validStatsFieldsCLI)
	return statsOutput{
		AssetsTotal:   selectedOutputValue(show[core.FieldStatsAssetsTotal], r.AssetsTotal),
		EdgesTotal:    selectedOutputValue(show[core.FieldStatsEdgesTotal], r.EdgesTotal),
		NotesExists:   selectedOutputValue(show[core.FieldStatsNotesExists], r.NotesExists),
		NotesTotal:    selectedOutputValue(show[core.FieldStatsNotesTotal], r.NotesTotal),
		PhantomsTotal: selectedOutputValue(show[core.FieldStatsPhantomsTotal], r.PhantomsTotal),
		TagsTotal:     selectedOutputValue(show[core.FieldStatsTagsTotal], r.TagsTotal),
		WikilinkMode:  selectedOutputValue(show[core.FieldStatsWikilinkMode] && includeMode, r.WikilinkMode),
	}
}
