package core

type LinkType string

const (
	LinkTypeWikilink            LinkType = "wikilink"
	LinkTypeMarkdown            LinkType = "markdown"
	LinkTypeMarkdownReference   LinkType = "markdown_reference"
	LinkTypeFrontmatterWikilink LinkType = "frontmatter_wikilink"
)

var rewriteLinkTypes = []LinkType{LinkTypeWikilink, LinkTypeMarkdown, LinkTypeFrontmatterWikilink}

func linkTypeSQLIn(column string, types []LinkType) {}
