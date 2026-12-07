package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/diagnostic"
)

const buildIndexHint = "hint: run 'mdhop build' to create or update the index. Reuse the same values for any --vault, --db, and --config flags you specified."

func emptyIfNil[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}

// printWarnings writes meta normalization warnings to stderr.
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

// parseFields splits a comma-separated field string into a slice.
// Returns nil for empty input.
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

// validateFormat checks that format is "json" or "text".
func validateFormat(format string) error {
	if format != "json" && format != "text" {
		return diagnostic.Errorf("invalid format: %q (must be json or text)", format)
	}
	return nil
}

// validateFields checks that all fields are in the valid set.
// name is used in the error message (e.g. "resolve", "query").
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

type outputField struct {
	name  string
	value any
}

func outputFieldsMap(fields []outputField) map[string]any {
	m := make(map[string]any, len(fields))
	for _, f := range fields {
		m[f.name] = f.value
	}
	return m
}

func printOutputFieldsText(w io.Writer, fields []outputField) error {
	output := &textErrorWriter{w: w}
	for _, f := range fields {
		fmt.Fprintf(output, "%s: %s\n", f.name, escapeText(fmt.Sprint(f.value)))
	}
	return output.err
}

// printStringListText writes a labeled list as YAML-ish text.
func printStringListText(w io.Writer, label string, items []string) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(w, "%s:\n", label)
	for _, item := range items {
		fmt.Fprintf(w, "- %s\n", escapeText(item))
	}
}

// textErrorWriter retains the first write error so text formatters can return it
// after emitting their complete output shape.
type textErrorWriter struct {
	w   io.Writer
	err error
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

// encodeJSON writes v as indented JSON to w.
func encodeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// --- Shared NodeInfo JSON form (used by query and search) ---

type jsonNodeInfo struct {
	Type   core.NodeType `json:"type"`
	Name   string        `json:"name"`
	Path   string        `json:"path,omitempty"`
	Exists *bool         `json:"exists,omitempty"`
}

func toJSONNodeInfo(n core.NodeInfo) jsonNodeInfo {
	ji := jsonNodeInfo{Type: n.Type, Name: n.Name}
	if n.Type == core.NodeTypeNote || n.Type == core.NodeTypeAsset {
		ji.Path = n.Path
		ji.Exists = &n.Exists
	}
	return ji
}

// --- Mutation shared output (delete/update/add/move/disambiguate/convert/repair/simplify) ---

// rewrittenJSON is the JSON-serializable form of RewrittenLink.
type rewrittenJSON struct {
	File string `json:"file"`
	Old  string `json:"old"`
	New  string `json:"new"`
}

func toRewrittenJSON(rls []core.RewrittenLink) []rewrittenJSON {
	out := make([]rewrittenJSON, len(rls))
	for i, r := range rls {
		out[i] = rewrittenJSON{File: r.File, Old: r.OldLink, New: r.NewLink}
	}
	return out
}

type rewrittenJSONOutput struct {
	Rewritten []rewrittenJSON `json:"rewritten"`
}

func printRewrittenJSON(w io.Writer, rewritten []core.RewrittenLink) error {
	return encodeJSON(w, rewrittenJSONOutput{Rewritten: toRewrittenJSON(rewritten)})
}

func printRewrittenText(w io.Writer, rls []core.RewrittenLink) error {
	if len(rls) == 0 {
		return nil
	}
	output := &textErrorWriter{w: w}
	w = output
	fmt.Fprintln(w, "rewritten:")
	for _, r := range rls {
		fmt.Fprintf(w, "- file: %s\n", escapeText(r.File))
		fmt.Fprintf(w, "  old: %s\n", quoteText(r.OldLink))
		fmt.Fprintf(w, "  new: %s\n", quoteText(r.NewLink))
	}
	return output.err
}

// --- Repair / Simplify shared helpers ---

type skippedJSON struct {
	File       string   `json:"file"`
	RawLink    string   `json:"raw_link"`
	Basename   string   `json:"basename"`
	Candidates []string `json:"candidates"`
}

func printSkippedText(w io.Writer, sls []core.SkippedLink) {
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

func printRewriteResultText(w io.Writer, rewritten []core.RewrittenLink, skipped []core.SkippedLink) error {
	output := &textErrorWriter{w: w}
	w = output
	printRewrittenText(w, rewritten)
	printSkippedText(w, skipped)
	return output.err
}

func toSkippedJSON(sls []core.SkippedLink) []skippedJSON {
	out := make([]skippedJSON, len(sls))
	for i, s := range sls {
		out[i] = skippedJSON{
			File:       s.File,
			RawLink:    s.RawLink,
			Basename:   s.Basename,
			Candidates: s.Candidates,
		}
	}
	return out
}

type rewriteResultJSONOutput struct {
	Rewritten []rewrittenJSON `json:"rewritten"`
	Skipped   []skippedJSON   `json:"skipped"`
}

func printRewriteResultJSON(w io.Writer, rewritten []core.RewrittenLink, skipped []core.SkippedLink) error {
	out := rewriteResultJSONOutput{
		Rewritten: toRewrittenJSON(rewritten),
		Skipped:   toSkippedJSON(skipped),
	}
	return encodeJSON(w, out)
}
