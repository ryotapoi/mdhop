package linkmodel

type LinkType struct{ _ [0]func() }
type Syntax uint8

const WikiSyntax Syntax = 1

func (LinkType) String() string { return "wikilink" }
func (LinkType) Syntax() Syntax { return WikiSyntax }
