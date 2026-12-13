package main

import (
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

type updateJSONOutput struct {
	Updated   jsonList[string] `json:"updated"`
	Deleted   jsonList[string] `json:"deleted"`
	Phantomed jsonList[string] `json:"phantomed"`
}

func printUpdateText(w *textErrorWriter, r *core.UpdateResult) error {
	printStringListText(w, "updated", r.Updated)
	printStringListText(w, "deleted", r.Deleted)
	printStringListText(w, "phantomed", r.Phantomed)
	return w.err
}

func printUpdateJSON(w io.Writer, r *core.UpdateResult) error {
	out := updateJSONOutput{
		Updated:   jsonArray(r.Updated),
		Deleted:   jsonArray(r.Deleted),
		Phantomed: jsonArray(r.Phantomed),
	}
	return encodeJSON(w, out)
}
