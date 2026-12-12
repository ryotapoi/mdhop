package core

func Add() {
	var local []LinkType
	local = []LinkType{LinkTypeWikilink, LinkTypeMarkdown}
	linkTypeSQLIn("e.link_type", local)
}

func Update()       {}
func RenamedMove()  {}
func MoveDir()      {}
func Disambiguate() {}
func Simplify()     {}
func Repair()       {}
