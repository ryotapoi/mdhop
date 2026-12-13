package docrefs_test

import "testing"

func TestPresentVariant(t *testing.T) {}

var TestValue = func(t *testing.T) {}

type fixture struct{}

func (fixture) TestMethod(t *testing.T) {}

func TestBoundaryMissingSuffixVariant(t *testing.T) {}

func TestContractUnlinked(t *testing.T) {}

func TestContractLinked(t *testing.T) {}
