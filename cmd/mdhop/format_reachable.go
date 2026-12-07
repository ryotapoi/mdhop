package main

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/ryotapoi/mdhop/internal/core"
)

const reachableRouteSeparator = " -> "

var validReachableFieldsCLI = map[string]bool{
	"reachable":   true,
	"unreachable": true,
}

func printReachableJSON(w io.Writer, r *core.ReachableResult, fields []string) error {
	show := fieldSet(fields, validReachableFieldsCLI)
	m := make(map[string]any)
	m["from"] = r.From
	if show["reachable"] {
		m["reachable"] = emptyIfNil(r.Reachable)
	}
	if show["unreachable"] {
		m["unreachable"] = emptyIfNil(r.Unreachable)
	}
	if r.Routes != nil {
		m["routes"] = r.Routes
	}
	return encodeJSON(w, m)
}

func printReachableText(w io.Writer, r *core.ReachableResult, fields []string) error {
	output := &textErrorWriter{w: w}
	w = output
	show := fieldSet(fields, validReachableFieldsCLI)
	if show["reachable"] && len(r.Reachable) > 0 {
		fmt.Fprintln(w, "reachable:")
		for _, p := range r.Reachable {
			fmt.Fprintf(w, "- %s\n", escapeText(p))
		}
	}
	if show["unreachable"] && len(r.Unreachable) > 0 {
		fmt.Fprintln(w, "unreachable:")
		for _, p := range r.Unreachable {
			fmt.Fprintf(w, "- %s\n", escapeText(p))
		}
	}
	if len(r.Routes) > 0 {
		fmt.Fprintln(w, "routes:")
		targets := make([]string, 0, len(r.Routes))
		for t := range r.Routes {
			targets = append(targets, t)
		}
		sort.Strings(targets)
		for _, t := range targets {
			route := make([]string, len(r.Routes[t]))
			for i, path := range r.Routes[t] {
				route[i] = formatReachableRoutePath(path)
			}
			fmt.Fprintf(w, "- %s: %s\n", formatReachableRoutePath(t), strings.Join(route, reachableRouteSeparator))
		}
	}
	return output.err
}

func formatReachableRoutePath(path string) string {
	if strings.Contains(path, reachableRouteSeparator) {
		return quoteText(path)
	}
	return escapeText(path)
}
