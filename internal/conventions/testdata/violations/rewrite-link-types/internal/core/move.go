package core

import (
	"slices"

	"example.com/rewrite-filters/internal/indexdb"
)

func copiedRewriteFilter(links []LinkType) []LinkType {
	return slices.DeleteFunc(links, func(kind LinkType) bool {
		return string(kind.String()) != "wikilink" && string(kind.String()) != "markdown"
	})
}

func filterBySwitch(kind LinkType) bool {
	switch kind.String() {
	case "wikilink", "markdown":
		return true
	}
	return false
}

func filterBySkip(kinds []LinkType) {
	for _, kind := range kinds {
		if kind.String() == "frontmatter_wikilink" {
			continue
		}
		_ = kind
	}
}

func literalSQLFilter() string {
	const column = "e.link_type"
	return column + " IN ('wikilink', 'markdown')"
}

func mapFilter() {
	selected := make([]LinkType, 1)
	selected[0] = LinkTypeWikilink
}

func filterOneKind(links []LinkType) []LinkType {
	return slices.DeleteFunc(links, func(kind LinkType) bool {
		return kind.String() != "wikilink"
	})
}

func filterByLocalList(kind LinkType) bool {
	var selected []LinkType
	selected = append(selected, LinkTypeWikilink)
	selected = append(selected, LinkTypeMarkdown)
	indexdb.LinkTypeIn("e.link_type", selected)
	return false
}

type rewriteEntry struct {
	raw      string
	linkType LinkType
}

func collectIncomingRewrites(candidate rewriteEntry) []rewriteEntry {
	indexdb.LinkTypeIn("e.link_type", rewriteLinkTypes)
	var incoming []rewriteEntry
	if candidate.linkType.String() != "frontmatter_wikilink" {
		incoming = append(incoming, candidate)
	}
	return incoming
}

func addSyntaxSpecificRewrite(kind LinkType, original string) []rewriteEntry {
	var incoming []rewriteEntry
	if kind.String() == "markdown" {
		if original != "" {
			markdownRewrite := rewriteEntry{linkType: kind}
			incoming = append(incoming, markdownRewrite)
		}
	}
	return incoming
}

func rejectKindInElse(candidate rewriteEntry) []rewriteEntry {
	indexdb.LinkTypeIn("e.link_type", rewriteLinkTypes)
	var incoming []rewriteEntry
	for range 1 {
		if candidate.linkType.String() == "frontmatter_wikilink" {
			continue
		} else {
			incoming = append(incoming, candidate)
		}
	}
	return incoming
}

func rejectKindInElseIf(candidate rewriteEntry, applicable bool) []rewriteEntry {
	var incoming []rewriteEntry
	if !applicable {
		return incoming
	} else if candidate.linkType.String() == "frontmatter_wikilink" {
		return incoming
	} else {
		incoming = append(incoming, candidate)
	}
	return incoming
}

func rejectKindInSwitch(candidate rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	switch candidate.linkType.String() {
	case "frontmatter_wikilink":
	default:
		incoming = append(incoming, candidate)
	}
	return incoming
}

func rejectKindInConditionSwitch(candidate rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	switch {
	case string(candidate.linkType.String()) == "frontmatter_wikilink":
	default:
		incoming = append(incoming, candidate)
	}
	return incoming
}

func keepRewriteForBothSyntaxes(candidate rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	if candidate.linkType.String() == "markdown" {
		candidate.raw = "markdown"
		incoming = append(incoming, candidate)
	} else {
		candidate.raw = "wiki"
		incoming = append(incoming, candidate)
	}
	return incoming
}

func keepRewriteThroughFallthrough(candidate rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	switch candidate.linkType.String() {
	case "markdown":
		candidate.raw = "markdown"
		fallthrough
	default:
		incoming = append(incoming, candidate)
	}
	return incoming
}

func validateMovePhantomWikilinks() {
	indexdb.LinkTypeIn("e.link_type", wikiLinkTypes)
}
