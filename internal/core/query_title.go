package core

import (
	"path"
	"strings"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"gopkg.in/yaml.v3"
)

func queryTitle(content []byte, notePath string) string {
	lines := strings.Split(string(content), "\n")
	if end := linkparse.FrontmatterEnd(lines); end >= 0 {
		if title := queryFrontmatterTitle(lines[:end+1]); title != "" {
			return title
		}
		lines = lines[end+1:]
	}
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lines[i] = line
		if title := queryHeadingTitle(lines[i:]); title != "" {
			return title
		}
		break
	}
	name := path.Base(notePath)
	return strings.TrimSuffix(name, path.Ext(name))
}

func queryFrontmatterTitle(lines []string) string {
	mapping, err := linkparse.ParseFrontmatterMapping(lines)
	if err != nil {
		return ""
	}
	for i := 0; i < len(mapping.Content); i += 2 {
		key, value := mapping.Content[i], mapping.Content[i+1]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || key.Value != "title" {
			continue
		}
		if value.Kind == yaml.AliasNode {
			value = value.Alias
		}
		if value.Kind == yaml.ScalarNode && value.Tag == "!!str" {
			return strings.TrimSpace(value.Value)
		}
		break
	}
	return ""
}

func queryHeadingTitle(bodyLines []string) string {
	if !linkparse.IsATXHeading(bodyLines[0]) {
		return ""
	}
	source := []byte(strings.Join(bodyLines, "\n"))
	document := queryHeadParser.Parse(text.NewReader(source))
	heading, ok := document.FirstChild().(*ast.Heading)
	if !ok || heading.Level != 1 {
		return ""
	}
	if plain := renderQueryPlainLines(heading, source, bodyLines[:1], 1); len(plain) > 0 {
		return plain[0]
	}
	return ""
}
