package main

import (
	"fmt"
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

const diagnoseBrokenAnchorsOutput = "broken_anchors"

type diagnoseJSONOutput struct {
	AssetBasenameConflicts selection[jsonList[diagnoseJSONConflict]]         `json:"asset_basename_conflicts,omitzero"`
	BasenameConflicts      selection[jsonList[diagnoseJSONConflict]]         `json:"basename_conflicts,omitzero"`
	BrokenAnchors          selection[jsonList[diagnoseJSONBrokenAnchor]]     `json:"broken_anchors,omitzero"`
	Phantoms               selection[jsonList[string]]                       `json:"phantoms,omitzero"`
	RuleResolvedLinks      selection[jsonList[diagnoseJSONRuleResolvedLink]] `json:"rule_resolved_links,omitzero"`
}

type diagnoseJSONConflict struct {
	Name  string           `json:"name"`
	Paths jsonList[string] `json:"paths"`
}

type diagnoseJSONBrokenAnchor struct {
	SourcePath string `json:"source_path"`
	RawLink    string `json:"raw_link"`
	TargetPath string `json:"target_path"`
	Fragment   string `json:"fragment"`
}

type diagnoseJSONRuleResolvedLink struct {
	SourcePath string           `json:"source_path"`
	Line       int              `json:"line"`
	RawLink    string           `json:"raw_link"`
	Name       string           `json:"name"`
	Target     string           `json:"target"`
	Candidates jsonList[string] `json:"candidates"`
	Rule       string           `json:"rule"`
}

func printDiagnoseJSON(w io.Writer, r *core.DiagnoseResult, fields []string) error {
	var out diagnoseJSONOutput
	if core.DiagnoseFieldSelected(core.FieldDiagnoseBasenameConflicts, fields) {
		out.BasenameConflicts = selected(toDiagnoseJSONConflicts(r.BasenameConflicts))
	}
	if core.DiagnoseFieldSelected(core.FieldDiagnoseAssetBasenameConflicts, fields) {
		out.AssetBasenameConflicts = selected(toDiagnoseJSONConflicts(r.AssetBasenameConflicts))
	}
	if core.DiagnoseFieldSelected(core.FieldDiagnosePhantoms, fields) {
		out.Phantoms = selected(jsonArray(r.Phantoms))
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
		out.BrokenAnchors = selected(jsonArray(anchors))
	}
	if core.DiagnoseFieldSelected(core.FieldDiagnoseRuleResolvedLinks, fields) {
		links := make([]diagnoseJSONRuleResolvedLink, len(r.RuleResolvedLinks))
		for i, link := range r.RuleResolvedLinks {
			links[i] = diagnoseJSONRuleResolvedLink{
				SourcePath: link.SourcePath, Line: link.Line, RawLink: link.RawLink,
				Name: link.Name, Target: link.Target, Candidates: nullableJSONList(link.Candidates), Rule: link.Rule,
			}
		}
		out.RuleResolvedLinks = selected(jsonArray(links))
	}
	return encodeJSON(w, out)
}

func toDiagnoseJSONConflicts(conflicts []core.BasenameConflict) jsonList[diagnoseJSONConflict] {
	out := make([]diagnoseJSONConflict, len(conflicts))
	for i, c := range conflicts {
		out[i] = diagnoseJSONConflict{Name: c.Name, Paths: nullableJSONList(c.Paths)}
	}
	return jsonArray(out)
}

func printDiagnoseText(w *textErrorWriter, r *core.DiagnoseResult, fields []string) error {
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
	return w.err
}
