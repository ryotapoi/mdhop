package core

import (
	"errors"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestFrontmatterSingleLinkValues(t *testing.T) {
	for _, value := range []string{"[[A]]", "[[A#Heading|alias]]", "[[#Heading]]", "[[A]] [[B]]", "prose [[A]]", "[[A]] prose", " [[A]]", "[[A]] ", "![[A]]"} {
		t.Run(value, func(t *testing.T) {
			want := value == "[[A]]" || value == "[[A#Heading|alias]]" || value == "[[#Heading]]"
			content := "---\nref: \"" + value + "\"\n---\n"
			parsed := linkparse.ParseStrict(content)
			links := filterByType(parsed.Links, linkmodel.FrontmatterWikilink)
			if (len(links) == 1) != want {
				t.Fatalf("links = %+v, want single=%v", links, want)
			}
			if len(parsed.Meta) != 1 || parsed.Meta[0].Value != value {
				t.Fatalf("meta = %+v", parsed.Meta)
			}
		})
	}
	if links := filterByType(linkparse.ParseStrict("[[A]] [[B]]").Links, linkmodel.Wikilink); len(links) != 2 {
		t.Fatalf("body links = %+v", links)
	}
}

func TestMetaCheckSingleLinkValues(t *testing.T) {
	vault := t.TempDir()
	buildTestWrite(t, vault, "Existing.md", "# Existing\n")
	buildTestWrite(t, vault, "A.md", "---\nrelated: [\"[[Existing]]\", \"[[Missing]]\", \"[[Existing]] [[Ignored]]\", \"prose [[Ignored]]\", \"[[Ignored]] prose\", \" [[Ignored]]\"]\n---\n")
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []MetaValueKind{MetaKindAuto, MetaKindWikilink} {
		result, err := MetaCheck(vault, MetaCheckOptions{Keys: []string{"related"}, Kind: kind})
		if err != nil {
			t.Fatal(err)
		}
		want := 1
		if kind == MetaKindWikilink {
			want = 5
		}
		if len(result.Issues) != want {
			t.Fatalf("%s issues=%+v", kind, result.Issues)
		}
		for _, issue := range result.Issues {
			reason := ReasonNotWikilink
			if issue.Value == "[[Missing]]" {
				reason = ReasonNotFound
			}
			if issue.Reason != reason {
				t.Fatalf("issue=%+v", issue)
			}
		}
	}
	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT count(*) FROM nodes WHERE name='Ignored'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("Ignored nodes=%d, %v", count, err)
	}
}

func TestRewriteFrontmatterPreservesOrdinaryStrings(t *testing.T) {
	content := "---\nsafe: \"[[B]]\"\nmultiple: \"[[B]] [[Missing]]\"\nprose: \"text [[B]]\"\nencoded: \"\\u005b\\u005bB\\u005d\\u005d prose\"\n---\n"
	got, err := rewriteFrontmatterCandidate([]byte(content), []rewriteEntry{plannedFrontmatterRewrite("[[B]]", "[[C]]", 2)})
	if err != nil || string(got) != strings.Replace(content, "[[B]]", "[[C]]", 1) {
		t.Fatalf("candidate=%q err=%v", got, err)
	}
	for _, line := range []int{3, 4, 5} {
		got, err := rewriteFrontmatterCandidate([]byte(content), []rewriteEntry{plannedFrontmatterRewrite("[[B]]", "[[C]]", line)})
		var missing *missingRewriteLink
		if !errors.As(err, &missing) || got != nil {
			t.Fatalf("line %d candidate=%q err=%v, want excluded-value rejection", line, got, err)
		}
	}
}

func TestFrontmatterOrdinaryStringsDoNotBlockMutation(t *testing.T) {
	vault := newStrictMoveVault(t, map[string]string{"A.md": "---\nsafe: \"[[B]]\"\ntext: \"[[Ambig]] [[../../outside]]\"\n---\n", "B.md": "# B\n", "one/Ambig.md": "# Ambig\n", "two/Ambig.md": "# Ambig\n"})
	if _, err := runMutationUpdate(t, vault, UpdateOptions{Files: []string{"A.md"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := runMutationMove(t, vault, MoveOptions{From: "B.md", To: "C.md"}); err != nil {
		t.Fatal(err)
	}
	if got := readVaultFile(t, vault, "A.md"); got != "---\nsafe: \"[[C]]\"\ntext: \"[[Ambig]] [[../../outside]]\"\n---\n" {
		t.Fatalf("source=%q", got)
	}
	edges := queryEdges(t, dbPath(vault), "A.md")
	if len(edges) != 1 || edges[0].rawLink != "[[C]]" {
		t.Fatalf("edges=%+v", edges)
	}
}
