package main

import (
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

var validResolveFields = map[string]bool{
	core.FieldResolveType:    true,
	core.FieldResolveName:    true,
	core.FieldResolvePath:    true,
	core.FieldResolveExists:  true,
	core.FieldResolveSubpath: true,
}

func printResolveJSON(w io.Writer, r *core.ResolveResult, fields []string) error {
	return encodeJSON(w, outputFieldsMap(resolveOutputFields(r, fields)))
}

func printResolveText(w io.Writer, r *core.ResolveResult, fields []string) error {
	return printOutputFieldsText(w, resolveOutputFields(r, fields))
}

func resolveOutputFields(r *core.ResolveResult, fields []string) []outputField {
	show := fieldSet(fields, validResolveFields)
	hasPath := r.Type == core.NodeTypeNote || r.Type == core.NodeTypeAsset
	var out []outputField
	add := func(name string, applicable bool, value any) {
		if show[name] && applicable {
			out = append(out, outputField{name, value})
		}
	}
	add(core.FieldResolveType, true, r.Type)
	add(core.FieldResolveName, true, r.Name)
	add(core.FieldResolvePath, hasPath, r.Path)
	add(core.FieldResolveExists, hasPath, r.Exists)
	add(core.FieldResolveSubpath, r.Subpath != "", r.Subpath)
	return out
}
