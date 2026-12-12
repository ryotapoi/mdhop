package core

func skipBeforeRegistration(candidates []rewriteEntry) []rewriteEntry {
	linkTypeSQLIn("e.link_type", rewriteLinkTypes)
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		switch candidate.linkType {
		case LinkTypeFrontmatterWikilink:
			continue
		}
		incoming = append(incoming, candidate)
	}
	return incoming
}

func skipBeforeRegistrationWithoutTag(candidates []rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		switch {
		case string(candidate.linkType) == "frontmatter_wikilink":
			continue
		}
		incoming = append(incoming, candidate)
	}
	return incoming
}

func skipWithCondition(candidates []rewriteEntry, applicable bool) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		if candidate.linkType == LinkTypeFrontmatterWikilink && applicable {
			candidate.raw = ""
			continue
		}
		incoming = append(incoming, candidate)
	}
	return incoming
}

func returnBeforeRegistration(candidate rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	switch candidate.linkType {
	case LinkTypeFrontmatterWikilink:
		return incoming
	}
	return append(incoming, candidate)
}

func skipViaFallthrough(candidates []rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		switch candidate.linkType {
		case LinkTypeFrontmatterWikilink:
			fallthrough
		case LinkTypeMarkdown:
			continue
		}
		incoming = append(incoming, candidate)
	}
	return incoming
}

func registerAfterSwitch(candidates []rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		switch candidate.linkType {
		case LinkTypeMarkdown:
			candidate.raw = "markdown"
			break
		default:
			candidate.raw = "wiki"
		}
		incoming = append(incoming, candidate)
	}
	return incoming
}

func registerAfterInnerLoop(candidates []rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		for range 1 {
			if candidate.linkType == LinkTypeMarkdown {
				continue
			}
			candidate.raw = "wiki"
		}
		incoming = append(incoming, candidate)
	}
	return incoming
}

func registerBeforeSyntaxDispatch(candidates []rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		incoming = append(incoming, candidate)
		if candidate.linkType == LinkTypeMarkdown {
			continue
		}
		candidate.raw = "wiki"
	}
	return incoming
}

func skipBeforePathValidation(candidates []rewriteEntry, skipQuoted, pathUnchanged bool) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		switch candidate.linkType {
		case LinkTypeFrontmatterWikilink:
			if skipQuoted {
				continue
			}
		}
		if pathUnchanged {
			continue
		}
		incoming = append(incoming, candidate)
	}
	return incoming
}

func keepAfterMixedSwitch(candidates []rewriteEntry, toPath string) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		switch {
		case toPath == "":
			continue
		case candidate.linkType == LinkTypeFrontmatterWikilink:
			candidate.raw = "quoted"
		}
		incoming = append(incoming, candidate)
	}
	return incoming
}

func skipBeforeCopyRegistration(candidates []rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		switch candidate.linkType {
		case LinkTypeFrontmatterWikilink:
			continue
		}
		planned := candidate
		incoming = append(incoming, planned)
	}
	return incoming
}

func skipBeforeAssignedCopyRegistration(candidates []rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		if candidate.linkType == LinkTypeFrontmatterWikilink && candidate.raw != "" {
			candidate.raw = ""
			continue
		}
		var planned rewriteEntry
		planned = candidate
		var prepared = planned
		incoming = append(incoming, prepared)
	}
	return incoming
}

func registerAfterCopiedSyntaxProcessing(candidates []rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		var planned = candidate
		switch {
		case candidate.linkType == LinkTypeMarkdown:
			planned.raw = "markdown"
		default:
			planned.raw = "wiki"
		}
		incoming = append(incoming, planned)
	}
	return incoming
}

func registerCreatedRewrite(kind LinkType) []rewriteEntry {
	var incoming []rewriteEntry
	var planned rewriteEntry
	if kind == LinkTypeMarkdown {
		planned = rewriteEntry{linkType: kind}
		incoming = append(incoming, planned)
	}
	return incoming
}

func skipBeforeJoiningCopies(candidates []rewriteEntry, nearest bool) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		switch candidate.linkType {
		case LinkTypeFrontmatterWikilink:
			continue
		}
		var planned rewriteEntry
		if nearest {
			planned = candidate
			planned.raw = "nearest"
		} else {
			var original = candidate
			planned = original
			planned.raw = "strict"
		}
		incoming = append(incoming, planned)
	}
	return incoming
}

func registerAfterJoiningCopies(candidates []rewriteEntry, invalidPath bool) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		if invalidPath {
			continue
		}
		var planned rewriteEntry
		if candidate.linkType == LinkTypeMarkdown {
			planned = candidate
			planned.raw = "markdown"
		} else {
			planned = candidate
			planned.raw = "wiki"
		}
		incoming = append(incoming, planned)
	}
	return incoming
}

func registerDistinctCandidates(wiki, markdown rewriteEntry) []rewriteEntry {
	var planned rewriteEntry
	if wiki.linkType == LinkTypeMarkdown {
		planned = markdown
	} else {
		planned = wiki
	}
	return append([]rewriteEntry(nil), planned)
}

func skipBeforeJoiningCases(candidates []rewriteEntry, mode int) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		if candidate.linkType == LinkTypeFrontmatterWikilink && candidate.raw != "" {
			continue
		}
		var planned rewriteEntry
		switch mode {
		case 1:
			planned = candidate
		case 2:
			continue
		default:
			planned = candidate
		}
		incoming = append(incoming, planned)
	}
	return incoming
}
