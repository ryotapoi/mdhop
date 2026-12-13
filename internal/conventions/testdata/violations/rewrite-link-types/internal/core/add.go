package core

import "example.com/rewrite-filters/internal/indexdb"

func Add() {
	var local []LinkType
	local = []LinkType{LinkTypeWikilink, LinkTypeMarkdown}
	indexdb.LinkTypeIn("e.link_type", local)
}

func Update()       {}
func RenamedMove()  {}
func MoveDir()      {}
func Disambiguate() {}
func Simplify()     {}
func Repair()       {}
