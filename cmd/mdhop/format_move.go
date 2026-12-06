package main

import (
	"fmt"
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

type moveJSONOutput struct {
	From      string          `json:"from"`
	To        string          `json:"to"`
	Rewritten []rewrittenJSON `json:"rewritten"`
	*moveRetargetedJSON
}

func printMoveText(w io.Writer, from, to string, r *core.MoveResult) error {
	output := &textErrorWriter{w: w}
	w = output
	fmt.Fprintf(w, "from: %s\n", escapeText(from))
	fmt.Fprintf(w, "to: %s\n", escapeText(to))
	printRewrittenText(w, r.Rewritten)
	printMoveRetargetedText(w, r.Retargeted)
	return output.err
}

func printMoveJSON(w io.Writer, from, to string, r *core.MoveResult) error {
	out := moveJSONOutput{
		From:      from,
		To:        to,
		Rewritten: toRewrittenJSON(r.Rewritten),
	}
	if r.Retargeted != nil {
		out.moveRetargetedJSON = &moveRetargetedJSON{Retargeted: toRetargetedJSON(r.Retargeted)}
	}
	return encodeJSON(w, out)
}

type moveRetargetedJSON struct {
	Retargeted []retargetedLinkJSON `json:"retargeted"`
}

func printMoveRetargetedText(w io.Writer, links []core.RetargetedLink) {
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
