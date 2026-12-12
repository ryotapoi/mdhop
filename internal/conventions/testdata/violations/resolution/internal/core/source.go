package core

import "example.com/resolver-fixture/internal/resolution"

const basenameCandidateSQL = "WHERE name = ? COLLATE NOCASE OR name GLOB '*' OR instr(name, char(0))"

type registered struct{}

func (registered) Candidates() []string { return nil }

type unregistered struct{}

func (*unregistered) Candidates() []string { return nil }

func queries(exec func(string)) {
	const folded = "LOW" + "ER(name) = ?"
	var query string
	query = "SELECT id FROM nodes WHERE name COLLATE NOCASE = ?"
	exec(folded)
	exec(query)
}

var _ resolution.CandidateSource = (*unregistered)(nil)
