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
	AssetsTotal   *int                    `json:"assets_total,omitempty"`
	EdgesTotal    *int                    `json:"edges_total,omitempty"`
	NotesExists   *int                    `json:"notes_exists,omitempty"`
	NotesTotal    *int                    `json:"notes_total,omitempty"`
	PhantomsTotal *int                    `json:"phantoms_total,omitempty"`
	TagsTotal     *int                    `json:"tags_total,omitempty"`
	WikilinkMode  *linkmodel.WikilinkMode `json:"wikilink_mode,omitempty"`
}

func printStatsJSON(w io.Writer, r *core.StatsResult, fields []string) error {
	return encodeJSON(w, statsOutputFields(r, fields, true))
}

func printStatsText(w io.Writer, r *core.StatsResult, fields []string) error {
	out := statsOutputFields(r, fields, len(fields) > 0)
	output := &textErrorWriter{w: w}
	printOutputFieldText(output, core.FieldStatsNotesTotal, out.NotesTotal)
	printOutputFieldText(output, core.FieldStatsNotesExists, out.NotesExists)
	printOutputFieldText(output, core.FieldStatsEdgesTotal, out.EdgesTotal)
	printOutputFieldText(output, core.FieldStatsTagsTotal, out.TagsTotal)
	printOutputFieldText(output, core.FieldStatsPhantomsTotal, out.PhantomsTotal)
	printOutputFieldText(output, core.FieldStatsAssetsTotal, out.AssetsTotal)
	printOutputFieldText(output, core.FieldStatsWikilinkMode, out.WikilinkMode)
	return output.err
}

func statsOutputFields(r *core.StatsResult, fields []string, includeMode bool) statsOutput {
	show := fieldSet(fields, validStatsFieldsCLI)
	return statsOutput{
		AssetsTotal:   selectedOutputValue(show[core.FieldStatsAssetsTotal], &r.AssetsTotal),
		EdgesTotal:    selectedOutputValue(show[core.FieldStatsEdgesTotal], &r.EdgesTotal),
		NotesExists:   selectedOutputValue(show[core.FieldStatsNotesExists], &r.NotesExists),
		NotesTotal:    selectedOutputValue(show[core.FieldStatsNotesTotal], &r.NotesTotal),
		PhantomsTotal: selectedOutputValue(show[core.FieldStatsPhantomsTotal], &r.PhantomsTotal),
		TagsTotal:     selectedOutputValue(show[core.FieldStatsTagsTotal], &r.TagsTotal),
		WikilinkMode:  selectedOutputValue(show[core.FieldStatsWikilinkMode] && includeMode, &r.WikilinkMode),
	}
}
