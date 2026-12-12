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
	Exists  *bool               `json:"exists,omitempty"`
	Name    *string             `json:"name,omitempty"`
	Path    *string             `json:"path,omitempty"`
	Subpath *string             `json:"subpath,omitempty"`
	Type    *linkmodel.NodeType `json:"type,omitempty"`
}

func printResolveJSON(w io.Writer, r *core.ResolveResult, fields []string) error {
	return encodeJSON(w, resolveOutputFields(r, fields))
}

func printResolveText(w io.Writer, r *core.ResolveResult, fields []string) error {
	out := resolveOutputFields(r, fields)
	output := &textErrorWriter{w: w}
	printOutputFieldText(output, core.FieldResolveType, out.Type)
	printOutputFieldText(output, core.FieldResolveName, out.Name)
	printOutputFieldText(output, core.FieldResolvePath, out.Path)
	printOutputFieldText(output, core.FieldResolveExists, out.Exists)
	printOutputFieldText(output, core.FieldResolveSubpath, out.Subpath)
	return output.err
}

func resolveOutputFields(r *core.ResolveResult, fields []string) resolveOutput {
	show := fieldSet(fields, validResolveFields)
	hasPath := r.Type == linkmodel.NodeTypeNote || r.Type == linkmodel.NodeTypeAsset
	return resolveOutput{
		Exists:  selectedOutputValue(show[core.FieldResolveExists] && hasPath, &r.Exists),
		Name:    selectedOutputValue(show[core.FieldResolveName], &r.Name),
		Path:    selectedOutputValue(show[core.FieldResolvePath] && hasPath, &r.Path),
		Subpath: selectedOutputValue(show[core.FieldResolveSubpath] && r.Subpath != "", &r.Subpath),
		Type:    selectedOutputValue(show[core.FieldResolveType], &r.Type),
	}
}
