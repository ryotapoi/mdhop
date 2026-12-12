package resolution

import db "database/sql"

type CandidateSource interface {
	Candidates() []string
}

var _ *db.DB
