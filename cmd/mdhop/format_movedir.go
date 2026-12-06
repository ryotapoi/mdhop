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
	Moved     []movedFileJSON `json:"moved"`
	Rewritten []rewrittenJSON `json:"rewritten"`
	*optionalRetargetedJSON
}

func printMoveDirText(w io.Writer, r *core.MoveDirResult) error {
	output := &textErrorWriter{w: w}
	w = output
	if len(r.Moved) > 0 {
		fmt.Fprintln(w, "moved:")
		for _, m := range r.Moved {
			fmt.Fprintf(w, "- from: %s\n", escapeText(m.From))
			fmt.Fprintf(w, "  to: %s\n", escapeText(m.To))
		}
	}
	printRewrittenText(w, r.Rewritten)
	printOptionalRetargetedText(w, r.Retargeted)
	return output.err
}

func printMoveDirJSON(w io.Writer, r *core.MoveDirResult) error {
	moved := make([]movedFileJSON, len(r.Moved))
	for i, m := range r.Moved {
		moved[i] = movedFileJSON{From: m.From, To: m.To}
	}
	out := moveDirJSONOutput{
		Moved:     moved,
		Rewritten: toRewrittenJSON(r.Rewritten),
	}
	if r.Retargeted != nil {
		out.optionalRetargetedJSON = &optionalRetargetedJSON{Retargeted: toRetargetedJSON(r.Retargeted)}
	}
	return encodeJSON(w, out)
}
