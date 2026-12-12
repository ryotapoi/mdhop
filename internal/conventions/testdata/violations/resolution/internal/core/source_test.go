package core

import (
	"testing"

	"example.com/resolver-fixture/internal/resolution"
)

var sideRegistration = [...]any{(*unregistered)(nil)}

type resolverComparison struct {
	resolve func() []string
}

func compareCandidateSource(_ string, src resolution.CandidateSource) resolverComparison {
	return resolverComparison{resolve: src.Candidates}
}

func TestResolverBackendsAgree(t *testing.T) {
	for _, backend := range []resolverComparison{
		compareCandidateSource("used", registered{}),
	} {
		if got := backend.resolve(); len(got) != 0 {
			t.Fatal(got)
		}
	}
	for _, backend := range []resolverComparison{
		compareCandidateSource("unused", &unregistered{}),
	} {
		_ = backend
	}
}
