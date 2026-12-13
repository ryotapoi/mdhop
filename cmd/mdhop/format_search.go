package main

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/core"
)

var validSearchComputedFields = map[string]bool{
	core.FieldLines:         true,
	core.FieldOutgoingCount: true,
	core.FieldIncomingCount: true,
}

const metaFieldPrefix = "meta."

func validateSearchFields(fields []string) error {
	for _, f := range fields {
		if f == "meta" || validSearchComputedFields[f] {
			continue
		}
		if strings.HasPrefix(f, metaFieldPrefix) && len(f) > len(metaFieldPrefix) {
			continue
		}
		return fmt.Errorf("unknown search field: %s", f)
	}
	return nil
}

type searchJSONItem struct {
	jsonNodeInfo
	Lines         selection[int]              `json:"lines,omitzero"`
	OutgoingCount selection[int]              `json:"outgoing_count,omitzero"`
	IncomingCount selection[int]              `json:"incoming_count,omitzero"`
	Meta          map[string]jsonList[string] `json:"meta,omitempty"`
	Head          selection[jsonList[string]] `json:"head,omitzero"`
}

type searchJSONOutput struct {
	Total int                      `json:"total"`
	Items jsonList[searchJSONItem] `json:"items"`
}

type searchCountJSONOutput struct {
	Count int `json:"count"`
}

func printSearchCountJSON(w io.Writer, count int) error {
	return encodeJSON(w, searchCountJSONOutput{Count: count})
}

func printSearchCountText(w *textErrorWriter, count int) error {
	fmt.Fprintf(w, "count: %d\n", count)
	return w.err
}

func printSearchJSON(w io.Writer, r *core.SearchResult, fields []string) error {
	wantLines := slices.Contains(fields, core.FieldLines)
	wantOut := slices.Contains(fields, core.FieldOutgoingCount)
	wantIn := slices.Contains(fields, core.FieldIncomingCount)

	items := make([]searchJSONItem, len(r.Items))
	for i, item := range r.Items {
		ji := searchJSONItem{jsonNodeInfo: toJSONNodeInfo(item.Node)}
		if wantLines {
			ji.Lines = selected(item.Lines)
		}
		if wantOut {
			ji.OutgoingCount = selected(item.OutgoingCount)
		}
		if wantIn {
			ji.IncomingCount = selected(item.IncomingCount)
		}
		if len(item.Meta) > 0 {
			ji.Meta = make(map[string]jsonList[string])
			for _, mr := range item.Meta {
				ji.Meta[mr.Key] = jsonArray(append(ji.Meta[mr.Key].items, mr.Value))
			}
		}
		if len(item.Head) > 0 {
			ji.Head = selected(jsonArray(item.Head))
		}
		items[i] = ji
	}
	out := searchJSONOutput{Total: r.Total, Items: jsonArray(items)}
	return encodeJSON(w, out)
}

func printSearchText(w *textErrorWriter, r *core.SearchResult, fields []string) error {
	wantLines := slices.Contains(fields, core.FieldLines)
	wantOut := slices.Contains(fields, core.FieldOutgoingCount)
	wantIn := slices.Contains(fields, core.FieldIncomingCount)

	fmt.Fprintf(w, "total: %d\n", r.Total)
	if len(r.Items) > 0 {
		fmt.Fprintln(w, "items:")
		for _, item := range r.Items {
			fmt.Fprintf(w, "- %s: %s\n", item.Node.Type, escapeText(item.Node.Path))
			if wantLines {
				fmt.Fprintf(w, "  lines: %d\n", item.Lines)
			}
			if wantOut {
				fmt.Fprintf(w, "  outgoing_count: %d\n", item.OutgoingCount)
			}
			if wantIn {
				fmt.Fprintf(w, "  incoming_count: %d\n", item.IncomingCount)
			}
			if len(item.Meta) > 0 {
				fmt.Fprintln(w, "  meta:")
				for _, m := range item.Meta {
					fmt.Fprintf(w, "  - %s: %s\n", escapeText(m.Key), escapeText(m.Value))
				}
			}
			if item.Head != nil && len(item.Head) > 0 {
				fmt.Fprintln(w, "  head:")
				for _, line := range item.Head {
					fmt.Fprintf(w, "  - %s\n", quoteText(line))
				}
			}
		}
	}
	return w.err
}
