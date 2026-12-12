package core

func isBodyPathLinkType(kind LinkType) bool {
	switch kind {
	case LinkTypeWikilink, LinkTypeMarkdown:
		return true
	}
	return false
}

func syntaxBranch(kind LinkType) string {
	switch kind {
	case LinkTypeWikilink, LinkTypeFrontmatterWikilink:
		return "wiki"
	case LinkTypeMarkdown, LinkTypeMarkdownReference:
		return "ordinary"
	}
	return ""
}

func useSharedSQLFilter() {
	linkTypeSQLIn("e.link_type", rewriteLinkTypes)
}

func validatesPath(kind LinkType, withinVault bool) bool {
	if kind == LinkTypeMarkdownReference && !withinVault {
		return false
	}
	return true
}
