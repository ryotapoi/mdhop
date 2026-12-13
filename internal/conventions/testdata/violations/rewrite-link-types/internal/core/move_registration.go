package core

import "example.com/rewrite-filters/internal/indexdb"

func skipBeforeRegistration(candidates []rewriteEntry) []rewriteEntry {
	indexdb.LinkTypeIn("e.link_type", rewriteLinkTypes)
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		switch candidate.linkType.String() {
		case "frontmatter_wikilink":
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
		case string(candidate.linkType.String()) == "frontmatter_wikilink":
			continue
		}
		incoming = append(incoming, candidate)
	}
	return incoming
}

func skipWithCondition(candidates []rewriteEntry, applicable bool) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		if candidate.linkType.String() == "frontmatter_wikilink" && applicable {
			candidate.raw = ""
			continue
		}
		incoming = append(incoming, candidate)
	}
	return incoming
}

func returnBeforeRegistration(candidate rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	switch candidate.linkType.String() {
	case "frontmatter_wikilink":
		return incoming
	}
	return append(incoming, candidate)
}

func skipViaFallthrough(candidates []rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		switch candidate.linkType.String() {
		case "frontmatter_wikilink":
			fallthrough
		case "markdown":
			continue
		}
		incoming = append(incoming, candidate)
	}
	return incoming
}

func registerAfterSwitch(candidates []rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		switch candidate.linkType.String() {
		case "markdown":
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
			if candidate.linkType.String() == "markdown" {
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
		if candidate.linkType.String() == "markdown" {
			continue
		}
		candidate.raw = "wiki"
	}
	return incoming
}

func skipBeforePathValidation(candidates []rewriteEntry, skipQuoted, pathUnchanged bool) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		switch candidate.linkType.String() {
		case "frontmatter_wikilink":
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
		case candidate.linkType.String() == "frontmatter_wikilink":
			candidate.raw = "quoted"
		}
		incoming = append(incoming, candidate)
	}
	return incoming
}

func skipBeforeCopyRegistration(candidates []rewriteEntry) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		switch candidate.linkType.String() {
		case "frontmatter_wikilink":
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
		if candidate.linkType.String() == "frontmatter_wikilink" && candidate.raw != "" {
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
		case candidate.linkType.String() == "markdown":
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
	if kind.String() == "markdown" {
		planned = rewriteEntry{linkType: kind}
		incoming = append(incoming, planned)
	}
	return incoming
}

func skipBeforeJoiningCopies(candidates []rewriteEntry, nearest bool) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		switch candidate.linkType.String() {
		case "frontmatter_wikilink":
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
		if candidate.linkType.String() == "markdown" {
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
	if wiki.linkType.String() == "markdown" {
		planned = markdown
	} else {
		planned = wiki
	}
	return append([]rewriteEntry(nil), planned)
}

func skipBeforeJoiningCases(candidates []rewriteEntry, mode int) []rewriteEntry {
	var incoming []rewriteEntry
	for _, candidate := range candidates {
		if candidate.linkType.String() == "frontmatter_wikilink" && candidate.raw != "" {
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
