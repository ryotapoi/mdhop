package core

import "example.com/link-type-classification/internal/linkmodel"

type name string

func filter(kind linkmodel.LinkType) bool {
	return name(kind.String()) == "wikilink"
}

func switchOnName(kind linkmodel.LinkType) bool {
	name := kind.String()
	switch name {
	case "wikilink":
		return true
	}
	return false
}
func inline(kind linkmodel.LinkType) bool {
	return func() bool { return kind.String() != "markdown" }()
}

func convertedSyntax(kind linkmodel.LinkType) bool {
	var syntax int
	syntax = int(kind.Syntax())
	return syntax == 1
}

func renamedParseRelativeLink(kind linkmodel.LinkType) bool {
	return kind.Syntax() == linkmodel.WikiSyntax
}

func rewriteRawLink(kind linkmodel.LinkType) bool {
	return kind.Syntax() == linkmodel.WikiSyntax
}
