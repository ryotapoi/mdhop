package main

import (
	"fmt"
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

type buildSkipJSON struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type retargetedLinkJSON struct {
	SourcePath string  `json:"source_path"`
	Line       int     `json:"line"`
	RawLink    string  `json:"raw_link"`
	Name       string  `json:"name"`
	OldTarget  string  `json:"old_target"`
	NewTarget  *string `json:"new_target"`
}

type buildComparisonJSON struct {
	Compared   bool                 `json:"compared"`
	Retargeted []retargetedLinkJSON `json:"retargeted"`
}

func printBuildJSON(w io.Writer, result *core.BuildResult) error {
	out := struct {
		Skipped []buildSkipJSON `json:"skipped"`
		*buildComparisonJSON
	}{Skipped: make([]buildSkipJSON, len(result.Skipped))}
	for i, skipped := range result.Skipped {
		out.Skipped[i] = buildSkipJSON{Path: skipped.Path, Reason: skipped.Reason}
	}
	if report := result.Comparison; report != nil {
		out.buildComparisonJSON = &buildComparisonJSON{
			Compared:   report.Compared,
			Retargeted: toRetargetedJSON(report.Retargeted),
		}
	}
	return encodeJSON(w, out)
}

func printBuildText(w io.Writer, report *core.BuildComparison) error {
	if report == nil {
		return nil
	}
	output := &textErrorWriter{w: w}
	fmt.Fprintf(output, "compared: %t\n", report.Compared)
	printRetargetedText(output, report.Retargeted)
	return output.err
}

func toRetargetedJSON(links []core.RetargetedLink) []retargetedLinkJSON {
	out := make([]retargetedLinkJSON, len(links))
	for i, link := range links {
		out[i] = retargetedLinkJSON(link)
	}
	return out
}

func printRetargetedText(w io.Writer, links []core.RetargetedLink) {
	for _, link := range links {
		target := "null"
		if link.NewTarget != nil {
			target = quoteText(*link.NewTarget)
		}
		fmt.Fprintf(w, "- %s:%d %s (name=%s): %s -> %s\n",
			escapeText(link.SourcePath), link.Line, quoteText(link.RawLink), quoteText(link.Name), quoteText(link.OldTarget), target)
	}
}
