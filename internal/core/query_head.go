package core

import (
	"bytes"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/clipperhouse/uax29/v2/graphemes"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	markdown "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var queryHeadLineBreaks = regexp.MustCompile(`\n+`)

func queryHead(content []byte, lines, chars *int) string {
	content = bytes.ReplaceAll(content, []byte("\r\n"), []byte("\n"))
	content = bytes.TrimSuffix(content, []byte("\r"))
	body := strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")
	if end := linkparse.FrontmatterEnd(body); end >= 0 {
		offset := 0
		for _, line := range body[:end+1] {
			offset += len(line) + 1
		}
		content = content[min(len(content), offset):]
		body = body[end+1:]
	}

	plain := strings.Join(plainQueryLines(content, body), "\n")
	if lines != nil {
		offset := 0
		for range *lines {
			end := strings.IndexByte(plain[offset:], '\n')
			if end < 0 {
				return plain
			}
			offset += end + 1
		}
		return plain[:offset-1]
	}
	plain = queryHeadLineBreaks.ReplaceAllString(plain, " ")
	clusters := graphemes.FromString(plain)
	for range *chars {
		if !clusters.Next() {
			return plain
		}
	}
	return plain[:clusters.End()]
}

var queryHeadParser = parser.NewParser(
	parser.WithBlockParsers(slices.DeleteFunc(parser.DefaultBlockParsers(), func(p util.PrioritizedValue) bool {
		// Parse the text around HTML tags as Markdown, including within HTML blocks.
		return p.Value == parser.NewHTMLBlockParser()
	})...),
	parser.WithBlockParsers(util.Prioritized(queryHeadingParser{parser.NewATXHeadingParser()}, 900)),
	parser.WithInlineParsers(parser.DefaultInlineParsers()...),
	parser.WithInlineParsers(
		util.Prioritized(queryWikilinkParser{}, 150),
		util.Prioritized(queryAutolinkParser{}, 250),
		util.Prioritized(extension.NewStrikethroughParser(), 500),
	),
	parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
	parser.WithParagraphTransformers(util.Prioritized(extension.NewTableParagraphTransformer(), 200)),
	parser.WithASTTransformers(util.Prioritized(extension.NewTableASTTransformer(), 0)),
)

type queryHeadingParser struct{ parser.BlockParser }

func (queryHeadingParser) Trigger() []byte { return nil }

func (p queryHeadingParser) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	line, _ := reader.PeekLine()
	trimmed := bytes.TrimLeftFunc(line, unicode.IsSpace)
	offset := len(line) - len(trimmed)
	original := pc.BlockOffset()
	if parent.Kind() != ast.KindDocument || offset == original || !bytes.HasPrefix(trimmed, []byte("#")) {
		return nil, parser.NoChildren
	}
	pc.SetBlockOffset(offset)
	node, state := p.BlockParser.Open(parent, reader, pc)
	pc.SetBlockOffset(original)
	return node, state
}

func isQueryPrefixBlock(node ast.Node, source []byte) bool {
	switch n := node.(type) {
	case *ast.Heading:
		return true
	case *ast.Paragraph:
		for i := range n.Lines().Len() {
			line := n.Lines().At(i)
			if len(bytes.TrimSpace(line.Value(source))) != 0 {
				return false
			}
		}
		return true
	}
	return false
}

type queryPlainLine struct {
	text strings.Builder
	code bool
}

func plainQueryLines(source []byte, rawLines []string) []string {
	document := queryHeadParser.Parse(text.NewReader(source))
	for first := document.FirstChild(); first != nil && isQueryPrefixBlock(first, source); first = document.FirstChild() {
		document.RemoveChild(document, first)
	}
	return renderQueryPlainLines(document, source, rawLines)
}

func renderQueryPlainLines(document ast.Node, source []byte, rawLines []string) []string {
	starts := make([]int, len(rawLines))
	for i := 1; i < len(rawLines); i++ {
		starts[i] = starts[i-1] + len(rawLines[i-1]) + 1
	}
	lines := make([]queryPlainLine, len(rawLines))
	newTableCell := false
	write := func(segment text.Segment, literal, code bool) {
		value := bytes.TrimSuffix(segment.Value(source), []byte("\n"))
		if !literal {
			value = util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(value)))
		}
		if len(value) != 0 || code {
			line := &lines[sort.SearchInts(starts, segment.Start+1)-1]
			if newTableCell && line.text.Len() != 0 {
				line.text.WriteByte(' ')
			}
			newTableCell = false
			line.text.Write(value)
			line.code = code
		}
	}

	ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if node.Kind() == markdown.KindTableCell {
			newTableCell = entering
		}
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := node.(type) {
		case *ast.Image:
			return ast.WalkSkipChildren, nil
		case *ast.Text:
			write(n.Segment, n.IsRaw(), false)
		case *ast.FencedCodeBlock, *ast.CodeBlock:
			for i := range node.Lines().Len() {
				write(node.Lines().At(i), true, true)
			}
		}
		return ast.WalkContinue, nil
	})

	var plain []string
	for i := range lines {
		line := &lines[i]
		value := line.text.String()
		if !line.code {
			value = strings.TrimRightFunc(value, unicode.IsSpace)
			if len(plain) == 0 {
				value = strings.TrimLeftFunc(value, unicode.IsSpace)
				if value == "" {
					continue
				}
			}
		}
		if value != "" || line.code || strings.TrimSpace(rawLines[i]) == "" {
			plain = append(plain, value)
		}
	}
	return plain
}

type queryWikilinkParser struct{}

func (queryWikilinkParser) Trigger() []byte { return []byte{'[', '!'} }

func (queryWikilinkParser) Parse(_ ast.Node, reader text.Reader, _ parser.Context) ast.Node {
	line, segment := reader.PeekLine()
	raw, embed := bytes.CutPrefix(line, []byte("!"))
	if !bytes.HasPrefix(raw, []byte("[[")) || bytes.HasPrefix(raw, []byte("[[[")) {
		return nil
	}
	end := bytes.Index(raw[2:], []byte("]]"))
	if end < 0 {
		return nil
	}
	link := string(raw[:end+4])
	parts := linkparse.SplitWikilinkParts(link, "")
	if parts.Target == "" && parts.Subpath == "" {
		return nil
	}
	if embed {
		reader.Advance(len(link) + 1)
		return ast.NewString(nil)
	}
	reader.Advance(len(link))
	start, stop := 2, len(link)-2
	if len(parts.Alias) > 1 {
		start = stop - len(parts.Alias) + 1
	} else {
		start += strings.LastIndexByte(parts.Target, '/') + 1
		stop -= len(parts.Alias)
	}
	return ast.NewRawTextSegment(text.NewSegment(segment.Start+start, segment.Start+stop))
}

type queryAutolinkParser struct{}

func (queryAutolinkParser) Trigger() []byte { return []byte{'<'} }

func (queryAutolinkParser) Parse(parent ast.Node, reader text.Reader, pc parser.Context) ast.Node {
	_, start := reader.Position()
	if parser.NewAutoLinkParser().Parse(parent, reader, pc) == nil {
		return nil
	}
	_, end := reader.Position()
	return ast.NewRawTextSegment(text.NewSegment(start.Start+1, end.Start-1))
}
