package main

import (
	"fmt"
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

type queryJSONOutput struct {
	Entry     jsonNodeInfo                       `json:"entry"`
	Backlinks selection[jsonList[jsonQueryNode]] `json:"backlinks,omitzero"`
	Outgoing  selection[jsonList[jsonQueryNode]] `json:"outgoing,omitzero"`
	TwoHop    selection[jsonList[jsonTwoHop]]    `json:"2hoplink,omitzero"`
	Page      jsonQueryPage                      `json:"page"`
}

type jsonTwoHop struct {
	jsonQueryNode
	Relation       jsonList[jsonQueryNode] `json:"relation"`
	HiddenRelation bool                    `json:"hidden_relation"`
}

type jsonQueryPage struct {
	Offset     int           `json:"offset"`
	Limit      optional[int] `json:"limit"`
	NextOffset optional[int] `json:"next_offset"`
}

func printQueryJSON(w io.Writer, r *core.QueryResult) error {
	out := queryJSONOutput{
		Entry: toJSONNodeInfo(r.Entry),
		Page: jsonQueryPage{
			Offset: r.Page.Offset, Limit: optionalPointer(r.Page.Limit), NextOffset: optionalPointer(r.Page.NextOffset),
		},
	}
	out.Backlinks = mapSelection(r.Backlinks, toJSONQueryNodes)
	out.Outgoing = mapSelection(r.Outgoing, toJSONQueryNodes)
	if r.TwoHop.IsSelected() {
		items := make([]jsonTwoHop, len(r.TwoHop.Value()))
		for i, target := range r.TwoHop.Value() {
			items[i] = jsonTwoHop{
				jsonQueryNode:  toJSONQueryNode(target.QueryNode),
				Relation:       toJSONQueryNodes(target.Relation),
				HiddenRelation: target.HiddenRelation,
			}
		}
		out.TwoHop = selected(jsonArray(items))
	}
	return encodeJSON(w, out)
}

func printQueryText(w *textErrorWriter, r *core.QueryResult) error {
	fmt.Fprintln(w, "entry:")
	writeQueryNodeText(w, r.Entry, "  ")
	if r.Backlinks.IsSelected() {
		writeQueryNodesText(w, core.FieldQueryBacklinks, r.Backlinks.Value())
	}
	if r.Outgoing.IsSelected() {
		writeQueryNodesText(w, core.FieldQueryOutgoing, r.Outgoing.Value())
	}
	if r.TwoHop.IsSelected() {
		fmt.Fprintln(w, "2hoplink:")
		if len(r.TwoHop.Value()) == 0 {
			fmt.Fprintln(w, "  （該当なし）")
		}
		for _, target := range r.TwoHop.Value() {
			writeQueryNodeText(w, target.NodeInfo, "  ")
			writeQueryPreviewText(w, target.QueryNode, "    ")
			fmt.Fprintln(w, "    relation:")
			for _, via := range target.Relation {
				writeQueryNodeText(w, via.NodeInfo, "      ")
				writeQueryPreviewText(w, via, "        ")
			}
			if target.HiddenRelation {
				fmt.Fprintln(w, "    hidden_relation: true")
			}
		}
	}
	fmt.Fprintln(w, "page:")
	fmt.Fprintf(w, "  offset: %d\n", r.Page.Offset)
	writeQueryPageNumberText(w, "limit", r.Page.Limit)
	writeQueryPageNumberText(w, "next_offset", r.Page.NextOffset)
	return w.err
}

func writeQueryNodesText(w *textErrorWriter, label string, nodes []core.QueryNode) {
	fmt.Fprintf(w, "%s:\n", label)
	if len(nodes) == 0 {
		fmt.Fprintln(w, "  （該当なし）")
	}
	for _, node := range nodes {
		writeQueryNodeText(w, node.NodeInfo, "  ")
		writeQueryPreviewText(w, node, "    ")
	}
}

func writeQueryNodeText(w *textErrorWriter, node core.NodeInfo, indent string) {
	identifier := node.Name
	if node.Type == linkmodel.NodeTypeNote || node.Type == linkmodel.NodeTypeAsset {
		identifier = node.Path
	}
	quoted := quoteJSONText(identifier)
	fmt.Fprintf(w, "%s%s %s\n", indent, node.Type, quoted)
}

func writeQueryPageNumberText(w *textErrorWriter, label string, value *int) {
	if value == nil {
		fmt.Fprintf(w, "  %s: null\n", label)
		return
	}
	fmt.Fprintf(w, "  %s: %d\n", label, *value)
}

type jsonQueryNode struct {
	jsonNodeInfo
	Title    optional[string]                      `json:"title,omitzero"`
	Head     optional[string]                      `json:"head,omitzero"`
	Snippet  selection[jsonList[jsonQuerySnippet]] `json:"snippet,omitzero"`
	RawLink  string                                `json:"raw_link,omitempty"`
	Location optional[jsonLinkLocation]            `json:"location,omitzero"`
}

type jsonLinkPosition struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

type jsonLinkLocation struct {
	Start jsonLinkPosition `json:"start"`
	End   jsonLinkPosition `json:"end"`
}
type jsonQuerySnippet struct {
	SourcePath string           `json:"source_path"`
	StartLine  int              `json:"start_line"`
	EndLine    int              `json:"end_line"`
	Lines      jsonList[string] `json:"lines"`
}

func toJSONQueryNodes(nodes []core.QueryNode) jsonList[jsonQueryNode] {
	items := make([]jsonQueryNode, len(nodes))
	for i, node := range nodes {
		items[i] = toJSONQueryNode(node)
	}
	return jsonArray(items)
}

func toJSONQueryNode(node core.QueryNode) jsonQueryNode {
	out := jsonQueryNode{jsonNodeInfo: toJSONNodeInfo(node.NodeInfo), Title: optionalPointer(node.Title), Head: optionalPointer(node.Head)}
	if node.Snippet.IsSelected() {
		snippets := make([]jsonQuerySnippet, len(node.Snippet.Value()))
		for i, s := range node.Snippet.Value() {
			snippets[i] = jsonQuerySnippet{s.SourcePath, s.LineStart, s.LineEnd, nullableJSONList(s.Lines)}
		}
		out.Snippet = selected(jsonArray(snippets))
	}
	out.RawLink = node.RawLink
	if node.Location != nil {
		loc := toJSONLinkLocation(*node.Location)
		out.Location = optionalPointer(&loc)
	}
	return out
}

func toJSONLinkLocation(loc core.LinkLocation) jsonLinkLocation {
	return jsonLinkLocation{
		Start: jsonLinkPosition{loc.Start.Line, loc.Start.Column},
		End:   jsonLinkPosition{loc.End.Line, loc.End.Column},
	}
}

func formatLinkLocationText(loc core.LinkLocation) string {
	return fmt.Sprintf("%d:%d-%d:%d", loc.Start.Line, loc.Start.Column, loc.End.Line, loc.End.Column)
}
func writeQueryPreviewText(w *textErrorWriter, node core.QueryNode, indent string) {
	if node.Title != nil {
		fmt.Fprintf(w, "%stitle: %s\n", indent, quoteJSONText(*node.Title))
	}
	if node.Head != nil {
		fmt.Fprintf(w, "%shead: %s\n", indent, quoteJSONText(*node.Head))
	}
	if node.Snippet.IsSelected() {
		if len(node.Snippet.Value()) == 0 {
			fmt.Fprintf(w, "%ssnippet: []\n", indent)
		} else {
			fmt.Fprintf(w, "%ssnippet:\n", indent)
			for _, s := range node.Snippet.Value() {
				quoted := quoteJSONText(s.SourcePath)
				fmt.Fprintf(w, "%s  source_path: %s\n%s  start_line: %d\n%s  end_line: %d\n%s  lines:\n", indent, quoted, indent, s.LineStart, indent, s.LineEnd, indent)
				for _, line := range s.Lines {
					quoted := quoteJSONText(line)
					fmt.Fprintf(w, "%s    %s\n", indent, quoted)
				}
			}
		}
	}
	if node.RawLink != "" {
		quoted := quoteJSONText(node.RawLink)
		fmt.Fprintf(w, "%sraw_link: %s\n", indent, quoted)
	}
	if node.Location != nil {
		fmt.Fprintf(w, "%slocation: %s\n", indent, formatLinkLocationText(*node.Location))
	}
}
