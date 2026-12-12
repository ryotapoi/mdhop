package constraints

import "github.com/ryotapoi/mdhop/internal/linkmodel"

var _ = linkmodel.Wikilink == linkmodel.Markdown
var _ map[linkmodel.LinkType]int

func classify(kind linkmodel.LinkType) {
	switch kind {
	case linkmodel.Wikilink:
	}
}
