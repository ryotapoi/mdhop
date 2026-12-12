package resolution

import (
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestSelectBasenameTable(t *testing.T) {
	from := vaultpath.Normalize("sub/Source.md")
	for _, tc := range []struct {
		name  string
		mode  linkmodel.WikilinkMode
		paths []string
		want  string
	}{
		{"none", linkmodel.WikilinkStrict, nil, ""},
		{"unique", linkmodel.WikilinkStrict, []string{"else/A.md"}, "else/A.md"},
		{"strict root", linkmodel.WikilinkStrict, []string{"sub/A.md", "A.md"}, "A.md"},
		{"strict ambiguous", linkmodel.WikilinkStrict, []string{"sub/A.md", "else/A.md"}, ""},
		{"strict multiple root spellings", linkmodel.WikilinkStrict, []string{"a.md", "A.md"}, "a.md"},
		{"nearest ignores root priority", linkmodel.WikilinkNearest, []string{"A.md", "sub/A.md"}, "sub/A.md"},
		{"off ignores root priority", linkmodel.WikilinkOff, []string{"A.md", "sub/A.md"}, "sub/A.md"},
		{"nearest directory traversal", linkmodel.WikilinkNearest, []string{"sub/z/A.md", "sub/a/deep/A.md"}, "sub/a/deep/A.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var candidates []Candidate
			for _, path := range tc.paths {
				candidates = append(candidates, makeCandidate(vaultpath.Normalize(path), path))
			}
			got, _, ok := selectBasename(tc.mode, from, candidates)
			if ok != (tc.want != "") || got.Path.String() != tc.want {
				t.Fatalf("selected %q (%v), want %q", got.Path, ok, tc.want)
			}
		})
	}
}

func TestBuilderSealKeepsPreviousCandidates(t *testing.T) {
	root, nested := vaultpath.Normalize("A.md"), vaultpath.Normalize("sub/A.md")
	from := vaultpath.Normalize("sub/Source.md")
	builder := NewBuilder(linkmodel.WikilinkNearest)
	builder.AddNote(root, "")
	before := builder.Seal()
	builder.AddNote(nested, "")
	after := builder.Seal()
	for _, tc := range []struct {
		maps *Maps
		want vaultpath.Path
	}{{before, root}, {after, nested}} {
		got, err := tc.maps.LookupBasename(from, "A")
		if err != nil || got.Path != tc.want {
			t.Fatalf("sealed snapshot selected %s, %v; want %s", got.Path, err, tc.want)
		}
	}
}
