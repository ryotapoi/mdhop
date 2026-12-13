package main

import (
	"fmt"
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

func printStatusJSON(w io.Writer, r *core.StatusResult) error {
	return encodeJSON(w, struct {
		Untracked jsonList[string] `json:"untracked"`
		Modified  jsonList[string] `json:"modified"`
		Deleted   jsonList[string] `json:"deleted"`
	}{
		Untracked: jsonArray(r.Untracked),
		Modified:  jsonArray(r.Modified),
		Deleted:   jsonArray(r.Deleted),
	})
}

func printStatusText(w *textErrorWriter, r *core.StatusResult) error {
	for _, group := range []struct {
		name  string
		paths []string
	}{
		{"untracked", r.Untracked},
		{"modified", r.Modified},
		{"deleted", r.Deleted},
	} {
		if len(group.paths) == 0 {
			continue
		}
		fmt.Fprintf(w, "%s:\n", group.name)
		for _, path := range group.paths {
			fmt.Fprintf(w, "- %s\n", escapeText(path))
		}
	}
	return w.err
}
