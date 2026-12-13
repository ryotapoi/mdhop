package main

import (
	"fmt"
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

type moveJSONOutput struct {
	From       string                                  `json:"from"`
	To         string                                  `json:"to"`
	Rewritten  jsonList[rewrittenJSON]                 `json:"rewritten"`
	Retargeted selection[jsonList[retargetedLinkJSON]] `json:"retargeted,omitzero"`
}

func printMoveText(w *textErrorWriter, from, to string, r *core.MoveResult) error {
	fmt.Fprintf(w, "from: %s\n", escapeText(from))
	fmt.Fprintf(w, "to: %s\n", escapeText(to))
	printRewrittenText(w, r.Rewritten)
	printOptionalRetargetedText(w, r.Retargeted)
	return w.err
}

func printMoveJSON(w io.Writer, from, to string, r *core.MoveResult) error {
	out := moveJSONOutput{
		From:       from,
		To:         to,
		Rewritten:  toRewrittenJSON(r.Rewritten),
		Retargeted: selectJSONList(r.Retargeted, toRetargetedJSON),
	}
	return encodeJSON(w, out)
}

func printOptionalRetargetedText(w *textErrorWriter, links []core.RetargetedLink) {
	if links == nil {
		return
	}
	if len(links) == 0 {
		fmt.Fprintln(w, "retargeted: []")
		return
	}
	fmt.Fprintln(w, "retargeted:")
	printRetargetedText(w, links)
}
