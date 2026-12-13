package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

const buildIndexHint = "hint: run 'mdhop build' to create or update the index. Reuse the same values for any --vault, --db, and --config flags you specified."

func printWarnings(warnings []core.MetaWarning) {
	for _, warning := range warnings {
		offset := -1
		if body, ok := strings.CutPrefix(warning.Text, warning.Path+":"); ok {
			if quote := strings.IndexByte(body, '"'); quote >= 0 {
				offset = len(warning.Text) - len(body) + quote
			}
		}
		message := diagnostic.WithGoQuotedValue(warning.Text, offset)
		fmt.Fprintf(os.Stderr, "warning: %s\n", formatDiagnostic(message))
	}
}

func parseFields(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func validateFormat(format string) error {
	if format != "json" && format != "text" {
		return diagnostic.Errorf("invalid format: %q (must be json or text)", format)
	}
	return nil
}

func validateFields(fields []string, valid map[string]bool, name string) error {
	for _, f := range fields {
		if !valid[f] {
			return fmt.Errorf("unknown %s field: %s", name, f)
		}
	}
	return nil
}

// fieldSet returns a read-only set of fields to show. If fields is nil/empty, all valid fields are shown.
func fieldSet(fields []string, valid map[string]bool) map[string]bool {
	if len(fields) == 0 {
		return valid
	}
	m := make(map[string]bool, len(fields))
	for _, f := range fields {
		m[f] = true
	}
	return m
}

func selectedOutputValue[T any](show bool, value T) selection[T] {
	if show {
		return selected(value)
	}
	return selection[T]{}
}

func printOutputFieldText[T any](w *textErrorWriter, name string, value selection[T]) {
	if value.value != nil {
		fmt.Fprintf(w, "%s: %s\n", name, escapeText(fmt.Sprint(*value.value)))
	}
}

func printStringListText(w *textErrorWriter, label string, items []string) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(w, "%s:\n", label)
	for _, item := range items {
		fmt.Fprintf(w, "- %s\n", escapeText(item))
	}
}

type textErrorWriter struct {
	w   io.Writer
	err error
}

func newTextErrorWriter(w io.Writer) *textErrorWriter {
	return &textErrorWriter{w: w}
}

func (w *textErrorWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.w.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		w.err = err
	}
	return n, err
}

func encodeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

type jsonNodeInfo struct {
	Type   linkmodel.NodeType `json:"type"`
	Name   string             `json:"name"`
	Path   string             `json:"path,omitempty"`
	Exists optional[bool]     `json:"exists,omitzero"`
}

func toJSONNodeInfo(n core.NodeInfo) jsonNodeInfo {
	ji := jsonNodeInfo{Type: n.Type, Name: n.Name}
	if n.Type == linkmodel.NodeTypeNote || n.Type == linkmodel.NodeTypeAsset {
		ji.Path = n.Path
		ji.Exists = optionalPointer(&n.Exists)
	}
	return ji
}

type rewrittenJSON struct {
	File string `json:"file"`
	Old  string `json:"old"`
	New  string `json:"new"`
}

func toRewrittenJSON(rls []core.RewrittenLink) jsonList[rewrittenJSON] {
	out := make([]rewrittenJSON, len(rls))
	for i, r := range rls {
		out[i] = rewrittenJSON{File: r.File, Old: r.OldLink, New: r.NewLink}
	}
	return jsonArray(out)
}

type rewrittenJSONOutput struct {
	Rewritten jsonList[rewrittenJSON] `json:"rewritten"`
}

func printRewrittenJSON(w io.Writer, rewritten []core.RewrittenLink) error {
	return encodeJSON(w, rewrittenJSONOutput{Rewritten: toRewrittenJSON(rewritten)})
}

func printRewrittenText(w *textErrorWriter, rls []core.RewrittenLink) error {
	if len(rls) == 0 {
		return nil
	}

	fmt.Fprintln(w, "rewritten:")
	for _, r := range rls {
		fmt.Fprintf(w, "- file: %s\n", escapeText(r.File))
		fmt.Fprintf(w, "  old: %s\n", quoteText(r.OldLink))
		fmt.Fprintf(w, "  new: %s\n", quoteText(r.NewLink))
	}
	return w.err
}

type skippedJSON struct {
	File       string           `json:"file"`
	RawLink    string           `json:"raw_link"`
	Basename   string           `json:"basename"`
	Candidates jsonList[string] `json:"candidates"`
}

func printSkippedText(w *textErrorWriter, sls []core.SkippedLink) {
	if len(sls) == 0 {
		return
	}
	fmt.Fprintln(w, "skipped:")
	for _, s := range sls {
		fmt.Fprintf(w, "- file: %s\n", escapeText(s.File))
		fmt.Fprintf(w, "  raw_link: %s\n", quoteText(s.RawLink))
		fmt.Fprintf(w, "  basename: %s\n", escapeText(s.Basename))
		fmt.Fprintln(w, "  candidates:")
		for _, c := range s.Candidates {
			fmt.Fprintf(w, "  - %s\n", escapeText(c))
		}
	}
}

func printRewriteResultText(w *textErrorWriter, rewritten []core.RewrittenLink, skipped []core.SkippedLink) error {
	printRewrittenText(w, rewritten)
	printSkippedText(w, skipped)
	return w.err
}

func toSkippedJSON(sls []core.SkippedLink) jsonList[skippedJSON] {
	out := make([]skippedJSON, len(sls))
	for i, s := range sls {
		out[i] = skippedJSON{
			File:       s.File,
			RawLink:    s.RawLink,
			Basename:   s.Basename,
			Candidates: nullableJSONList(s.Candidates),
		}
	}
	return jsonArray(out)
}

type rewriteResultJSONOutput struct {
	Rewritten jsonList[rewrittenJSON] `json:"rewritten"`
	Skipped   jsonList[skippedJSON]   `json:"skipped"`
}

func printRewriteResultJSON(w io.Writer, rewritten []core.RewrittenLink, skipped []core.SkippedLink) error {
	out := rewriteResultJSONOutput{
		Rewritten: toRewrittenJSON(rewritten),
		Skipped:   toSkippedJSON(skipped),
	}
	return encodeJSON(w, out)
}
