package main

import (
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

type addJSONOutput struct {
	Added     []string        `json:"added"`
	Promoted  []string        `json:"promoted"`
	Rewritten []rewrittenJSON `json:"rewritten"`
	*optionalRetargetedJSON
}

func printAddText(w io.Writer, r *core.AddResult) error {
	output := &textErrorWriter{w: w}
	w = output
	printStringListText(w, "added", r.Added)
	printStringListText(w, "promoted", r.Promoted)
	printRewrittenText(w, r.Rewritten)
	printOptionalRetargetedText(w, r.Retargeted)
	return output.err
}

func printAddJSON(w io.Writer, r *core.AddResult) error {
	out := addJSONOutput{
		Added:     emptyIfNil(r.Added),
		Promoted:  emptyIfNil(r.Promoted),
		Rewritten: toRewrittenJSON(r.Rewritten),
	}
	if r.Retargeted != nil {
		out.optionalRetargetedJSON = &optionalRetargetedJSON{Retargeted: toRetargetedJSON(r.Retargeted)}
	}
	return encodeJSON(w, out)
}
