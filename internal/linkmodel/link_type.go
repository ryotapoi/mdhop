package linkmodel

import (
	"database/sql/driver"
	"fmt"
)

type Syntax uint8

const (
	UnknownSyntax Syntax = iota
	WikiSyntax
	MarkdownSyntax
	ReferenceDefinition
	RawPath
	TagSyntax
)

type linkKind uint8

const (
	unknown linkKind = iota
	wikilink
	markdown
	markdownReference
	tag
	frontmatter
	frontmatterWikilink
	frontmatterPath
)

type linkTraits struct {
	name        string
	rewritable  bool
	pathChecked bool
	body        bool
	navigable   bool
	isTag       bool
	syntax      Syntax
}

var traits = [...]linkTraits{
	unknown:             {"", false, false, false, false, false, UnknownSyntax},
	wikilink:            {"wikilink", true, true, true, true, false, WikiSyntax},
	markdown:            {"markdown", true, true, true, true, false, MarkdownSyntax},
	markdownReference:   {"markdown_reference", false, true, true, true, false, ReferenceDefinition},
	tag:                 {"tag", false, false, true, false, true, TagSyntax},
	frontmatter:         {"frontmatter", false, false, false, false, true, TagSyntax},
	frontmatterWikilink: {"frontmatter_wikilink", true, true, false, true, false, WikiSyntax},
	frontmatterPath:     {"frontmatter_path", false, true, false, true, false, RawPath},
}

type LinkType struct {
	kind         linkKind
	unrecognized string
	_            [0]func()
}

var (
	Wikilink            = LinkType{kind: wikilink}
	Markdown            = LinkType{kind: markdown}
	MarkdownReference   = LinkType{kind: markdownReference}
	Tag                 = LinkType{kind: tag}
	Frontmatter         = LinkType{kind: frontmatter}
	FrontmatterWikilink = LinkType{kind: frontmatterWikilink}
	FrontmatterPath     = LinkType{kind: frontmatterPath}
)

func All() []LinkType {
	return Where(func(LinkType) bool { return true })
}

func Where(accept func(LinkType) bool) []LinkType {
	var types []LinkType
	for kind := 1; kind < len(traits); kind++ {
		typ := LinkType{kind: linkKind(kind)}
		if accept(typ) {
			types = append(types, typ)
		}
	}
	return types
}

func (t LinkType) Rewritable() bool  { return traits[t.kind].rewritable }
func (t LinkType) PathChecked() bool { return traits[t.kind].pathChecked }
func (t LinkType) Body() bool        { return traits[t.kind].body }
func (t LinkType) Navigable() bool   { return traits[t.kind].navigable }
func (t LinkType) IsTag() bool       { return traits[t.kind].isTag }
func (t LinkType) Syntax() Syntax    { return traits[t.kind].syntax }

func (t LinkType) IsWikilink() bool             { return t.Syntax() == WikiSyntax }
func (t LinkType) IsInlineMarkdown() bool       { return t.Syntax() == MarkdownSyntax }
func (t LinkType) HasReferenceDefinition() bool { return t.Syntax() == ReferenceDefinition }
func (t LinkType) IsRawPath() bool              { return t.Syntax() == RawPath }
func (t LinkType) UsesWikiBasename() bool       { return t.IsWikilink() || t.IsRawPath() }
func (t LinkType) UsesMarkdownDestination() bool {
	return t.IsInlineMarkdown() || t.HasReferenceDefinition()
}

func (t LinkType) String() string {
	if t.kind == unknown {
		return t.unrecognized
	}
	return traits[t.kind].name
}

func (t LinkType) Value() (driver.Value, error) { return t.String(), nil }

func (t *LinkType) Scan(src any) error {
	switch value := src.(type) {
	case string:
		return t.UnmarshalText([]byte(value))
	case []byte:
		return t.UnmarshalText(value)
	default:
		return fmt.Errorf("invalid stored link type: %T", src)
	}
}

func (t LinkType) MarshalText() ([]byte, error) { return []byte(t.String()), nil }

func Parse(name string) LinkType {
	for kind, row := range traits {
		if row.name == name {
			return LinkType{kind: linkKind(kind)}
		}
	}
	return LinkType{unrecognized: name}
}

func (t *LinkType) UnmarshalText(text []byte) error {
	*t = Parse(string(text))
	return nil
}
