package linkparse

import (
	"encoding/json"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

type savedBuildLink struct {
	Target                                        string
	Basename, Relative                            bool
	Type                                          linkmodel.LinkType
	Raw, FrontmatterKey, ReferenceTarget, Subpath string
	WikiSyntax                                    string `json:",omitempty"`
	Start, End                                    int
	InTable                                       bool
}

func saveLink(link Link) savedBuildLink {
	return savedBuildLink{link.target, link.isBasename, link.isRelative, link.linkType, link.rawLink, link.frontmatterKey, link.referenceTarget, link.subpath, link.wikiSyntax, link.lineStart, link.lineEnd, link.inTable}
}
func (link savedBuildLink) occurrence() Link {
	return Link{target: link.Target, isBasename: link.Basename, isRelative: link.Relative, linkType: link.Type, rawLink: link.Raw, wikiSyntax: link.WikiSyntax, frontmatterKey: link.FrontmatterKey, referenceTarget: link.ReferenceTarget, subpath: link.Subpath, lineStart: link.Start, lineEnd: link.End, inTable: link.InTable}
}
func EncodeSaved(link Link) ([]byte, error) {
	return json.Marshal(saveLink(link))
}
func DecodeSaved(encoded []byte) (Link, error) {
	var saved savedBuildLink
	if err := json.Unmarshal(encoded, &saved); err != nil {
		return Link{}, err
	}
	return saved.occurrence(), nil
}
