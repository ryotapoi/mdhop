package linkmodel_test

import (
	"encoding/json"
	"flag"
	"fmt"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/testutil"
)

var updateGolden = flag.Bool(testutil.GoldenUpdateFlag, false, testutil.GoldenUpdateHelp)

func TestLinkTypeTraitsPinned(t *testing.T) {
	var traits strings.Builder
	syntaxNames := map[linkmodel.Syntax]string{
		linkmodel.WikiSyntax:          "wiki",
		linkmodel.MarkdownSyntax:      "markdown",
		linkmodel.ReferenceDefinition: "reference_definition",
		linkmodel.RawPath:             "raw_path",
		linkmodel.TagSyntax:           "tag",
	}
	for _, kind := range linkmodel.Where(func(linkmodel.LinkType) bool { return true }) {
		fmt.Fprintf(&traits, "%s rewritable %t\n", kind, kind.Rewritable())
		fmt.Fprintf(&traits, "%s path_checked %t\n", kind, kind.PathChecked())
		fmt.Fprintf(&traits, "%s body %t\n", kind, kind.Body())
		fmt.Fprintf(&traits, "%s navigable %t\n", kind, kind.Navigable())
		fmt.Fprintf(&traits, "%s is_tag %t\n", kind, kind.IsTag())
		fmt.Fprintf(&traits, "%s uses_wiki_basename %t\n", kind, kind.UsesWikiBasename())
		syntax, ok := syntaxNames[kind.Syntax()]
		if !ok {
			t.Fatalf("missing syntax name for %s", kind)
		}
		fmt.Fprintf(&traits, "%s syntax %s\n", kind, syntax)
	}
	testutil.CheckGolden(t, "testdata/traits.golden", []byte(traits.String()), *updateGolden)
}

func TestLinkTypeStorageRoundTrip(t *testing.T) {
	for _, name := range []string{"wikilink", "markdown", "markdown_reference", "tag", "frontmatter", "frontmatter_wikilink", "frontmatter_path", "legacy_type", ""} {
		t.Run(name, func(t *testing.T) {
			var kind linkmodel.LinkType
			if err := kind.Scan(name); err != nil {
				t.Fatal(err)
			}
			if value, err := kind.Value(); err != nil || value != name {
				t.Fatalf("stored name = %q (%v), want %q", value, err, name)
			}
			encoded, err := json.Marshal(kind)
			if err != nil || string(encoded) != fmt.Sprintf("%q", name) {
				t.Fatalf("JSON = %s (%v), want %q", encoded, err, name)
			}
			var decoded linkmodel.LinkType
			if err := json.Unmarshal(encoded, &decoded); err != nil || decoded.String() != name {
				t.Fatalf("decoded name = %q (%v), want %q", decoded, err, name)
			}
		})
	}
}
