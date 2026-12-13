package main

import (
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

type deleteJSONOutput struct {
	Deleted   jsonList[string] `json:"deleted"`
	Phantomed jsonList[string] `json:"phantomed"`
}

func printDeleteText(w *textErrorWriter, r *core.DeleteResult) error {
	printStringListText(w, "deleted", r.Deleted)
	printStringListText(w, "phantomed", r.Phantomed)
	return w.err
}

func printDeleteJSON(w io.Writer, r *core.DeleteResult) error {
	out := deleteJSONOutput{
		Deleted:   jsonArray(r.Deleted),
		Phantomed: jsonArray(r.Phantomed),
	}
	return encodeJSON(w, out)
}
