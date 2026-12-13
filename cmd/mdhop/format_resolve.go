package main

import (
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

var validResolveFields = map[string]bool{
	core.FieldResolveType:    true,
	core.FieldResolveName:    true,
	core.FieldResolvePath:    true,
	core.FieldResolveExists:  true,
	core.FieldResolveSubpath: true,
}

type resolveOutput struct {
	Exists  selection[bool]               `json:"exists,omitzero"`
	Name    selection[string]             `json:"name,omitzero"`
	Path    selection[string]             `json:"path,omitzero"`
	Subpath selection[string]             `json:"subpath,omitzero"`
	Type    selection[linkmodel.NodeType] `json:"type,omitzero"`
}

func printResolveJSON(w io.Writer, r *core.ResolveResult, fields []string) error {
	return encodeJSON(w, resolveOutputFields(r, fields))
}

func printResolveText(w *textErrorWriter, r *core.ResolveResult, fields []string) error {
	out := resolveOutputFields(r, fields)

	printOutputFieldText(w, core.FieldResolveType, out.Type)
	printOutputFieldText(w, core.FieldResolveName, out.Name)
	printOutputFieldText(w, core.FieldResolvePath, out.Path)
	printOutputFieldText(w, core.FieldResolveExists, out.Exists)
	printOutputFieldText(w, core.FieldResolveSubpath, out.Subpath)
	return w.err
}

func resolveOutputFields(r *core.ResolveResult, fields []string) resolveOutput {
	show := fieldSet(fields, validResolveFields)
	hasPath := r.Type == linkmodel.NodeTypeNote || r.Type == linkmodel.NodeTypeAsset
	return resolveOutput{
		Exists:  selectedOutputValue(show[core.FieldResolveExists] && hasPath, r.Exists),
		Name:    selectedOutputValue(show[core.FieldResolveName], r.Name),
		Path:    selectedOutputValue(show[core.FieldResolvePath] && hasPath, r.Path),
		Subpath: selectedOutputValue(show[core.FieldResolveSubpath] && r.Subpath != "", r.Subpath),
		Type:    selectedOutputValue(show[core.FieldResolveType], r.Type),
	}
}
