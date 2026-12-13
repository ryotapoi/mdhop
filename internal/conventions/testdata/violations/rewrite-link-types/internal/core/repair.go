package core

import "example.com/rewrite-filters/internal/indexdb"

func isBodyPathLinkType(kind LinkType) bool {
	switch kind.String() {
	case "wikilink", "markdown":
		return true
	}
	return false
}

func syntaxBranch(kind LinkType) string {
	switch kind.String() {
	case "wikilink", "frontmatter_wikilink":
		return "wiki"
	case "markdown", "markdown_reference":
		return "ordinary"
	}
	return ""
}

func useSharedSQLFilter() {
	indexdb.LinkTypeIn("e.link_type", rewriteLinkTypes)
}

func validatesPath(kind LinkType, withinVault bool) bool {
	if kind.String() == "markdown_reference" && !withinVault {
		return false
	}
	return true
}
