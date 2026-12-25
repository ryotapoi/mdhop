package linkparse

import "github.com/ryotapoi/mdhop/internal/linkmodel"

func IndexedOccurrence(raw, syntax, reference string, kind linkmodel.LinkType, inTable bool, mode linkmodel.WikilinkMode) (Link, bool) {
	switch {
	case kind.IsWikilink():
		if !kind.Body() {
			return SingleFrontmatterWikilink(raw, 0, "")
		}
		return WikiOccurrence(raw, syntax, 0, inTable)
	case kind.IsRawPath():
		return FrontmatterPath(raw, 0)
	case kind.HasReferenceDefinition():
		return MarkdownOccurrence(reference, raw, kind, 0)
	case kind.IsInlineMarkdown():
		parsed := ParseBodyParagraph(BodyParagraphSource{Raw: raw, Table: inTable}, nil, mode)
		for _, candidate := range parsed.Occurrences {
			if candidate.linkType.IsInlineMarkdown() && candidate.rawLink == raw && !candidate.IsMarkdownSelfLink() {
				return candidate.Link, true
			}
		}
	default:
		if kind.IsTag() {
			return Link{rawLink: raw, target: raw, linkType: kind}, true
		}
	}
	return Link{}, false
}
