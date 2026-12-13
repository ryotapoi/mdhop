package main

import (
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

type addJSONOutput struct {
	Added      jsonList[string]                        `json:"added"`
	Promoted   jsonList[string]                        `json:"promoted"`
	Rewritten  jsonList[rewrittenJSON]                 `json:"rewritten"`
	Retargeted selection[jsonList[retargetedLinkJSON]] `json:"retargeted,omitzero"`
}

func printAddText(w *textErrorWriter, r *core.AddResult) error {
	printStringListText(w, "added", r.Added)
	printStringListText(w, "promoted", r.Promoted)
	printRewrittenText(w, r.Rewritten)
	printOptionalRetargetedText(w, r.Retargeted)
	return w.err
}

func printAddJSON(w io.Writer, r *core.AddResult) error {
	out := addJSONOutput{
		Added:      jsonArray(r.Added),
		Promoted:   jsonArray(r.Promoted),
		Rewritten:  toRewrittenJSON(r.Rewritten),
		Retargeted: selectJSONList(r.Retargeted, toRetargetedJSON),
	}
	return encodeJSON(w, out)
}
