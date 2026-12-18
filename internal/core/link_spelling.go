package core

import (
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/linkparse"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type linkSpelling struct {
	text                string
	wikiSyntax          string
	markdownDestination string
}

func rewrittenWikiSpelling(raw, syntax string, kind linkmodel.LinkType, path string, inTable bool) linkSpelling {
	text := rewriteWikilinkPath(raw, syntax, kind, path, inTable)
	return linkSpelling{text: text, wikiSyntax: rewrittenWikilinkSyntax(raw, syntax, text, inTable)}
}

func rewrittenMarkdownSpelling(tail markdownInlineTail, raw, path, fragment string) linkSpelling {
	destination := linkparse.EncodeMarkdownDestination(path, fragment)
	return linkSpelling{text: tail.Rewrite(raw, destination), markdownDestination: destination}
}

type linkSpellingSearch struct {
	source, target vaultpath.Path
	fragment       *string
	phantomName    *string
	kind           linkmodel.LinkType
	line           int
	inTable        bool
	allowSelfLink  bool
	shortest       bool
	shorterThan    int
	accept         func(linkOccur) bool
}

func (search linkSpellingSearch) choose(rm *resolveMaps, paths []string, render func(string) linkSpelling) string {
	var best string
	for _, path := range paths {
		candidate := render(path)
		if candidate.text == "" || search.shorterThan > 0 && len(candidate.text) >= search.shorterThan ||
			best != "" && len(candidate.text) >= len(best) {
			continue
		}
		if rm != nil && !search.preservesTarget(rm, candidate) {
			continue
		}
		if !search.shortest {
			return candidate.text
		}
		best = candidate.text
	}
	return best
}

func (search linkSpellingSearch) preservesTarget(rm *resolveMaps, candidate linkSpelling) bool {
	var link linkOccur
	var ok bool
	if search.kind.UsesMarkdownDestination() {
		var self bool
		link, self, ok = linkparse.MarkdownLink(candidate.markdownDestination, candidate.text, search.kind, search.line)
		ok = ok && (!self || search.allowSelfLink)
	} else {
		link, ok = linkparse.WikiOccurrence(candidate.text, candidate.wikiSyntax, search.line, search.inTable)
	}
	if !ok || search.accept != nil && !search.accept(link) {
		return false
	}
	resolved, fragment, err := resolveExistingLink(search.source, link, rm)
	return err == nil && resolved == search.target &&
		(search.fragment == nil || fragment == *search.fragment) &&
		(search.phantomName == nil || samePhantomName(search.source, link, *search.phantomName))
}

func samePhantomName(source vaultpath.Path, link linkOccur, expected string) bool {
	return vaultpath.PhantomName(unresolvedPathName(resolveLinkPath(source, link))) == vaultpath.PhantomName(expected)
}

func avoidsMarkdownSelfFallback(source vaultpath.Path, link linkOccur) bool {
	return !link.LinkType().UsesMarkdownDestination() || resolveLinkPath(source, link).SelfFallback == (vaultpath.Path{})
}
