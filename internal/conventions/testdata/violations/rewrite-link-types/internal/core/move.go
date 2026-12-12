package core

import "slices"

func copiedRewriteFilter(links []LinkType) []LinkType {
	return slices.DeleteFunc(links, func(kind LinkType) bool {
		return string(kind) != "wikilink" && string(kind) != "markdown"
	})
}

func filterBySwitch(kind LinkType) bool {
	switch kind {
	case LinkTypeWikilink, LinkTypeMarkdown:
		return true
	}
	return false
}

func filterBySkip(kinds []LinkType) {
	for _, kind := range kinds {
		if kind == LinkTypeFrontmatterWikilink {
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
	selected := make(map[LinkType]bool)
	selected[LinkTypeWikilink] = true
}

func filterOneKind(links []LinkType) []LinkType {
	return slices.DeleteFunc(links, func(kind LinkType) bool {
		return kind != LinkTypeWikilink
	})
}

func filterByLocalList(kind LinkType) bool {
	var selected []LinkType
	selected = append(selected, LinkTypeWikilink)
	selected = append(selected, LinkTypeMarkdown)
	return slices.Contains(selected, kind)
}

type rewriteEntry struct {
	raw      string
	linkType LinkType
}

func collectIncomingRewrites(candidate rewriteEntry) []rewriteEntry {
	linkTypeSQLIn("e.link_type", rewriteLinkTypes)
	var incoming []rewriteEntry
	if candidate.linkType != LinkTypeFrontmatterWikilink {
		incoming = append(incoming, candidate)
	}
	return incoming
}

func addSyntaxSpecificRewrite(kind LinkType, original string) []rewriteEntry {
	var incoming []rewriteEntry
	if kind == LinkTypeMarkdown {
		if original != "" {
			markdownRewrite := rewriteEntry{linkType: kind}
			incoming = append(incoming, markdownRewrite)
		}
	}
	return incoming
}

func rejectKindInElse(candidate rewriteEntry) []rewriteEntry {
	linkTypeSQLIn("e.link_type", rewriteLinkTypes)
	var incoming []rewriteEntry
	for range 1 {
		if candidate.linkType == LinkTypeFrontmatterWikilink {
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
	} else if candidate.linkType == LinkTypeFrontmatterWikilink {
		return incoming
	} else {
		incoming = append(incoming, candidate)
	}
	return incoming
}

func rejectKindInSwitch(candidate rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	switch candidate.linkType {
	case LinkTypeFrontmatterWikilink:
	default:
		incoming = append(incoming, candidate)
	}
	return incoming
}

func rejectKindInConditionSwitch(candidate rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	switch {
	case string(candidate.linkType) == "frontmatter_wikilink":
	default:
		incoming = append(incoming, candidate)
	}
	return incoming
}

func keepRewriteForBothSyntaxes(candidate rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	if candidate.linkType == LinkTypeMarkdown {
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
	switch candidate.linkType {
	case LinkTypeMarkdown:
		candidate.raw = "markdown"
		fallthrough
	default:
		incoming = append(incoming, candidate)
	}
	return incoming
}
