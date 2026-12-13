package main

import (
	"fmt"
	"io"
	"sort"

	"github.com/ryotapoi/mdhop/internal/core"
)

type inspectJSONOutput struct {
	Entry jsonNodeInfo                           `json:"entry"`
	Tags  selection[jsonList[string]]            `json:"tags,omitzero"`
	Meta  selection[map[string]jsonList[string]] `json:"meta,omitzero"`
	Head  selection[jsonList[string]]            `json:"head,omitzero"`
}

func printInspectJSON(w io.Writer, r *core.InspectResult) error {
	out := inspectJSONOutput{Entry: toJSONNodeInfo(r.Entry)}
	if r.Tags.IsSelected() {
		out.Tags = selected(jsonArray(r.Tags.Value()))
	}
	if r.Meta.IsSelected() {
		out.Meta = selected(mapJSONLists(r.Meta.Value()))
	}
	if r.Head.IsSelected() {
		out.Head = selected(jsonArray(r.Head.Value()))
	}
	return encodeJSON(w, out)
}

func printInspectText(w *textErrorWriter, r *core.InspectResult) error {
	fmt.Fprintln(w, "entry:")
	writeQueryNodeText(w, r.Entry, "  ")
	if r.Tags.IsSelected() {
		if len(r.Tags.Value()) == 0 {
			fmt.Fprintln(w, "tags: []")
		} else {
			fmt.Fprintln(w, "tags:")
			for _, tag := range r.Tags.Value() {
				fmt.Fprintf(w, "  tag %s\n", quoteText(tag))
			}
		}
	}
	if r.Meta.IsSelected() {
		if len(r.Meta.Value()) == 0 {
			fmt.Fprintln(w, "meta: {}")
		} else {
			fmt.Fprintln(w, "meta:")
			keys := make([]string, 0, len(r.Meta.Value()))
			for key := range r.Meta.Value() {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				for _, value := range r.Meta.Value()[key] {
					fmt.Fprintf(w, "  %s: %s\n", quoteText(key), quoteText(value))
				}
			}
		}
	}
	if r.Head.IsSelected() {
		if len(r.Head.Value()) == 0 {
			fmt.Fprintln(w, "head: []")
		} else {
			fmt.Fprintln(w, "head:")
			for _, line := range r.Head.Value() {
				fmt.Fprintf(w, "  %s\n", quoteText(line))
			}
		}
	}
	return w.err
}
