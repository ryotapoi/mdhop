package main

import (
	"fmt"
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

const diagnoseBrokenAnchorsOutput = "broken_anchors"

type diagnoseJSONConflict struct {
	Name  string   `json:"name"`
	Paths []string `json:"paths"`
}

type diagnoseJSONBrokenAnchor struct {
	SourcePath string `json:"source_path"`
	RawLink    string `json:"raw_link"`
	TargetPath string `json:"target_path"`
	Fragment   string `json:"fragment"`
}

type diagnoseJSONRuleResolvedLink struct {
	SourcePath string   `json:"source_path"`
	Line       int      `json:"line"`
	RawLink    string   `json:"raw_link"`
	Name       string   `json:"name"`
	Target     string   `json:"target"`
	Candidates []string `json:"candidates"`
	Rule       string   `json:"rule"`
}

func printDiagnoseJSON(w io.Writer, r *core.DiagnoseResult, fields []string) error {
	m := make(map[string]any)
	if core.DiagnoseFieldSelected(core.FieldDiagnoseBasenameConflicts, fields) {
		conflicts := make([]diagnoseJSONConflict, len(r.BasenameConflicts))
		for i, c := range r.BasenameConflicts {
			conflicts[i] = diagnoseJSONConflict{Name: c.Name, Paths: c.Paths}
		}
		m[core.FieldDiagnoseBasenameConflicts] = conflicts
	}
	if core.DiagnoseFieldSelected(core.FieldDiagnoseAssetBasenameConflicts, fields) {
		conflicts := make([]diagnoseJSONConflict, len(r.AssetBasenameConflicts))
		for i, c := range r.AssetBasenameConflicts {
			conflicts[i] = diagnoseJSONConflict{Name: c.Name, Paths: c.Paths}
		}
		m[core.FieldDiagnoseAssetBasenameConflicts] = conflicts
	}
	if core.DiagnoseFieldSelected(core.FieldDiagnosePhantoms, fields) {
		m[core.FieldDiagnosePhantoms] = emptyIfNil(r.Phantoms)
	}
	if core.DiagnoseFieldSelected(core.FieldDiagnoseAnchors, fields) {
		anchors := make([]diagnoseJSONBrokenAnchor, len(r.BrokenAnchors))
		for i, a := range r.BrokenAnchors {
			anchors[i] = diagnoseJSONBrokenAnchor{
				SourcePath: a.SourcePath,
				RawLink:    a.RawLink,
				TargetPath: a.TargetPath,
				Fragment:   a.Fragment,
			}
		}
		m[diagnoseBrokenAnchorsOutput] = anchors
	}
	if core.DiagnoseFieldSelected(core.FieldDiagnoseRuleResolvedLinks, fields) {
		links := make([]diagnoseJSONRuleResolvedLink, len(r.RuleResolvedLinks))
		for i, link := range r.RuleResolvedLinks {
			links[i] = diagnoseJSONRuleResolvedLink(link)
		}
		m[core.FieldDiagnoseRuleResolvedLinks] = links
	}
	return encodeJSON(w, m)
}

func printDiagnoseText(w io.Writer, r *core.DiagnoseResult, fields []string) error {
	output := &textErrorWriter{w: w}
	w = output
	if core.DiagnoseFieldSelected(core.FieldDiagnoseBasenameConflicts, fields) && len(r.BasenameConflicts) > 0 {
		fmt.Fprintf(w, "%s:\n", core.FieldDiagnoseBasenameConflicts)
		for _, c := range r.BasenameConflicts {
			fmt.Fprintf(w, "- name: %s\n", escapeText(c.Name))
			fmt.Fprintln(w, "  paths:")
			for _, p := range c.Paths {
				fmt.Fprintf(w, "  - %s\n", escapeText(p))
			}
		}
	}
	if core.DiagnoseFieldSelected(core.FieldDiagnoseAssetBasenameConflicts, fields) && len(r.AssetBasenameConflicts) > 0 {
		fmt.Fprintf(w, "%s:\n", core.FieldDiagnoseAssetBasenameConflicts)
		for _, c := range r.AssetBasenameConflicts {
			fmt.Fprintf(w, "- name: %s\n", escapeText(c.Name))
			fmt.Fprintln(w, "  paths:")
			for _, p := range c.Paths {
				fmt.Fprintf(w, "  - %s\n", escapeText(p))
			}
		}
	}
	if core.DiagnoseFieldSelected(core.FieldDiagnosePhantoms, fields) && len(r.Phantoms) > 0 {
		fmt.Fprintf(w, "%s:\n", core.FieldDiagnosePhantoms)
		for _, name := range r.Phantoms {
			fmt.Fprintf(w, "- %s\n", escapeText(name))
		}
	}
	if core.DiagnoseFieldSelected(core.FieldDiagnoseAnchors, fields) && len(r.BrokenAnchors) > 0 {
		fmt.Fprintf(w, "%s:\n", diagnoseBrokenAnchorsOutput)
		for _, a := range r.BrokenAnchors {
			fmt.Fprintf(w, "- source_path: %s\n", escapeText(a.SourcePath))
			fmt.Fprintf(w, "  raw_link: %s\n", quoteText(a.RawLink))
			fmt.Fprintf(w, "  target_path: %s\n", escapeText(a.TargetPath))
			fmt.Fprintf(w, "  fragment: %s\n", escapeText(a.Fragment))
		}
	}
	if core.DiagnoseFieldSelected(core.FieldDiagnoseRuleResolvedLinks, fields) && len(r.RuleResolvedLinks) > 0 {
		fmt.Fprintf(w, "%s:\n", core.FieldDiagnoseRuleResolvedLinks)
		for _, link := range r.RuleResolvedLinks {
			fmt.Fprintf(w, "- source_path: %s\n", escapeText(link.SourcePath))
			fmt.Fprintf(w, "  line: %d\n", link.Line)
			fmt.Fprintf(w, "  raw_link: %s\n", quoteText(link.RawLink))
			fmt.Fprintf(w, "  name: %s\n", escapeText(link.Name))
			fmt.Fprintf(w, "  target: %s\n", escapeText(link.Target))
			fmt.Fprintln(w, "  candidates:")
			for _, path := range link.Candidates {
				fmt.Fprintf(w, "  - %s\n", escapeText(path))
			}
			fmt.Fprintf(w, "  rule: %s\n", link.Rule)
		}
	}
	return output.err
}
