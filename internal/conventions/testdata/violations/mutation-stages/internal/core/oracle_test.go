package core

func Move() int { return 1 }

func runMutationWithoutOracle(_ int, _ string, f func() int) int { return f() }

var _ = Move()
var _ = Move
var _ = runMutationWithoutOracle(0, "", func() int { return Move() })

type IndexOperations struct{}

func (*IndexOperations) Add() int { return 1 }

type SetOperation struct{}

func (SetOperation) Set() int { return 1 }

var _ = WithIndexMutation(func() int { return new(IndexOperations).Add() })
var _ = (SetOperation{}).Set
