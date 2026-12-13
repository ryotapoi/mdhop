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
	SourcePath string           `json:"source_path"`
	Line       int              `json:"line"`
	RawLink    string           `json:"raw_link"`
	Name       string           `json:"name"`
	OldTarget  string           `json:"old_target"`
	NewTarget  optional[string] `json:"new_target"`
}

type buildComparisonJSON struct {
	Compared   bool                         `json:"compared"`
	Retargeted jsonList[retargetedLinkJSON] `json:"retargeted"`
}

func printBuildJSON(w io.Writer, result *core.BuildResult) error {
	skippedItems := make([]buildSkipJSON, len(result.Skipped))
	for i, skipped := range result.Skipped {
		skippedItems[i] = buildSkipJSON{Path: skipped.Path, Reason: skipped.Reason}
	}
	out := struct {
		Skipped jsonList[buildSkipJSON] `json:"skipped"`
		*buildComparisonJSON
	}{Skipped: jsonArray(skippedItems)}
	if report := result.Comparison; report != nil {
		out.buildComparisonJSON = &buildComparisonJSON{
			Compared: report.Compared, Retargeted: toRetargetedJSON(report.Retargeted),
		}
	}
	return encodeJSON(w, out)
}

func printBuildText(w *textErrorWriter, report *core.BuildComparison) error {
	if report == nil {
		return nil
	}

	fmt.Fprintf(w, "compared: %t\n", report.Compared)
	printRetargetedText(w, report.Retargeted)
	return w.err
}

func toRetargetedJSON(links []core.RetargetedLink) jsonList[retargetedLinkJSON] {
	out := make([]retargetedLinkJSON, len(links))
	for i, link := range links {
		out[i] = retargetedLinkJSON{
			SourcePath: link.SourcePath, Line: link.Line, RawLink: link.RawLink,
			Name: link.Name, OldTarget: link.OldTarget, NewTarget: optionalPointer(link.NewTarget),
		}
	}
	return jsonArray(out)
}

func printRetargetedText(w *textErrorWriter, links []core.RetargetedLink) {
	for _, link := range links {
		target := terminalText("null")
		if link.NewTarget != nil {
			target = quoteText(*link.NewTarget)
		}
		fmt.Fprintf(w, "- %s:%d %s (name=%s): %s -> %s\n",
			escapeText(link.SourcePath), link.Line, quoteText(link.RawLink), quoteText(link.Name), quoteText(link.OldTarget), target)
	}
}
