package main

import (
	"fmt"
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

type movedFileJSON struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type moveDirJSONOutput struct {
	Moved      jsonList[movedFileJSON]                 `json:"moved"`
	Rewritten  jsonList[rewrittenJSON]                 `json:"rewritten"`
	Retargeted selection[jsonList[retargetedLinkJSON]] `json:"retargeted,omitzero"`
}

func printMoveDirText(w *textErrorWriter, r *core.MoveDirResult) error {
	if len(r.Moved) > 0 {
		fmt.Fprintln(w, "moved:")
		for _, m := range r.Moved {
			fmt.Fprintf(w, "- from: %s\n", escapeText(m.From))
			fmt.Fprintf(w, "  to: %s\n", escapeText(m.To))
		}
	}
	printRewrittenText(w, r.Rewritten)
	printOptionalRetargetedText(w, r.Retargeted)
	return w.err
}

func printMoveDirJSON(w io.Writer, r *core.MoveDirResult) error {
	moved := make([]movedFileJSON, len(r.Moved))
	for i, m := range r.Moved {
		moved[i] = movedFileJSON{From: m.From, To: m.To}
	}
	out := moveDirJSONOutput{
		Moved:      jsonArray(moved),
		Rewritten:  toRewrittenJSON(r.Rewritten),
		Retargeted: selectJSONList(r.Retargeted, toRetargetedJSON),
	}
	return encodeJSON(w, out)
}
