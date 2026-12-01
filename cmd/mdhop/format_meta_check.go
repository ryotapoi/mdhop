package main

import (
	"fmt"
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

type metaIssueJSON struct {
	SourcePath string `json:"source_path"`
	Key        string `json:"key"`
	Value      string `json:"value"`
	Line       int    `json:"line"`
	Reason     string `json:"reason"`
}

type metaCheckJSONOutput struct {
	Issues []metaIssueJSON `json:"issues"`
}

func printMetaCheckJSON(w io.Writer, r *core.MetaCheckResult) error {
	issues := make([]metaIssueJSON, len(r.Issues))
	for i, is := range r.Issues {
		issues[i] = metaIssueJSON{
			SourcePath: is.SourcePath,
			Key:        is.Key,
			Value:      is.Value,
			Line:       is.Line,
			Reason:     string(is.Reason),
		}
	}
	return encodeJSON(w, metaCheckJSONOutput{Issues: issues})
}

func printMetaCheckText(w io.Writer, r *core.MetaCheckResult) error {
	if len(r.Issues) == 0 {
		return nil
	}
	output := &textErrorWriter{w: w}
	w = output
	fmt.Fprintln(w, "issues:")
	for _, is := range r.Issues {
		fmt.Fprintf(w, "- source_path: %s\n", escapeText(is.SourcePath))
		fmt.Fprintf(w, "  key: %s\n", escapeText(is.Key))
		fmt.Fprintf(w, "  value: %s\n", escapeText(is.Value))
		fmt.Fprintf(w, "  location: %s:%d\n", escapeText(is.SourcePath), is.Line)
		fmt.Fprintf(w, "  reason: %s\n", is.Reason)
	}
	return output.err
}
