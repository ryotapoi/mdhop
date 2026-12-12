package core

import "example.com/rewrite-filters/internal/linkmodel"

type LinkType = linkmodel.LinkType

var (
	LinkTypeWikilink            = linkmodel.Wikilink
	LinkTypeMarkdown            = linkmodel.Markdown
	LinkTypeMarkdownReference   = linkmodel.MarkdownReference
	LinkTypeFrontmatterWikilink = linkmodel.FrontmatterWikilink
	wikiLinkTypes               []LinkType
)

var rewriteLinkTypes = []LinkType{LinkTypeWikilink, LinkTypeMarkdown, LinkTypeFrontmatterWikilink}

func linkTypeSQLIn(column string, types []LinkType) {}
