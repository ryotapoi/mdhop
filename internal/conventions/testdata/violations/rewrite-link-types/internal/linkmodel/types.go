package linkmodel

type LinkType struct {
	name string
	_    [0]func()
}

func (kind LinkType) String() string { return kind.name }

var (
	Wikilink            = LinkType{name: "wikilink"}
	Markdown            = LinkType{name: "markdown"}
	MarkdownReference   = LinkType{name: "markdown_reference"}
	FrontmatterWikilink = LinkType{name: "frontmatter_wikilink"}
)
