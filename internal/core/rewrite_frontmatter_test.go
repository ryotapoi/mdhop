package core

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func plannedFrontmatterRewrite(old, new string, line int) rewriteEntry {
	return rewriteEntry{linkType: linkmodel.FrontmatterWikilink, rawLink: old, newRawLink: new, lineStart: line}
}

func TestFrontmatterPhysicalLinesAndSourceOrder(t *testing.T) {
	const content = "---\r\nstatus: active\u0085kind: note\r\n関連: [Target, \u2028\"[[Target]]\", '[[Target]]']\u2029tags: topic/child\r\n---\r\n"
	parsed := linkparse.Parse(content, []string{"関連"}, linkmodel.WikilinkStrict)
	wantMeta := []FrontmatterEntry{
		{Key: "status", Value: "active", Line: 2},
		{Key: "kind", Value: "note", Line: 2},
		{Key: "関連", Value: "Target", Line: 3},
		{Key: "関連", Value: "[[Target]]", Line: 3},
		{Key: "関連", Value: "[[Target]]", Line: 3},
		{Key: "tags", Value: "topic/child", Line: 3},
	}
	if !reflect.DeepEqual(parsed.Meta, wantMeta) {
		t.Errorf("metadata = %+v, want %+v", parsed.Meta, wantMeta)
	}
	var rawLinks []string
	for _, link := range parsed.Links {
		rawLinks = append(rawLinks, link.RawLink())
		if link.LineStart() != 3 || link.LineEnd() != 3 {
			t.Errorf("%s range = %d–%d, want 3–3", link.RawLink(), link.LineStart(), link.LineEnd())
		}
	}
	if want := []string{"Target", "[[Target]]", "[[Target]]", "#topic", "#topic/child"}; !slices.Equal(rawLinks, want) {
		t.Errorf("links in source order = %q, want %q", rawLinks, want)
	}
	got, err := rewriteFrontmatterCandidate([]byte(content), []rewriteEntry{
		plannedFrontmatterRewrite("[[Target]]", "[[First]]", 3),
		plannedFrontmatterRewrite("[[Target]]", "[[Second]]", 3),
	})
	want := strings.Replace(content, "\"[[Target]]\", '[[Target]]'", "\"[[First]]\", '[[Second]]'", 1)
	if err != nil || string(got) != want {
		t.Errorf("rewrite = %q, %v, want %q", got, err, want)
	}
}

func TestFrontmatterWikilinkOrderAcrossParseAndRewrite(t *testing.T) {
	const content = "---\nfirst: '[[Z]]'\nrelated: [Raw, ['[[B]]', [\"[[B]]\"]], '[[A]]']\ntags: [topic/child, '[[Tag]]']\nlast: '[[Fi]]'\n---\n"
	for _, tc := range []struct {
		content string
		want    []string
	}{
		{content, []string{"[[Z]]", "Raw", "[[B]]", "[[B]]", "[[A]]", "#topic", "#topic/child", "#[[Tag]]", "[[Fi]]"}},
		{strings.Replace(content, "['[[B]]', [\"[[B]]\"]]", "['[[Left]]', [\"[[Right]]\"]]", 1),
			[]string{"[[Z]]", "Raw", "[[Left]]", "[[Right]]", "[[A]]", "#topic", "#topic/child", "#[[Tag]]", "[[Fi]]"}},
	} {
		var got []string
		for _, link := range linkparse.Parse(tc.content, []string{"related"}, linkmodel.WikilinkStrict).Links {
			got = append(got, link.RawLink())
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("parsed links = %q, want %q", got, tc.want)
		}
	}
	got, err := rewriteFrontmatterCandidate([]byte(content), []rewriteEntry{
		plannedFrontmatterRewrite("[[B]]", "[[Left]]", 3),
		plannedFrontmatterRewrite("[[B]]", "[[Right]]", 3),
	})
	want := strings.Replace(content, "['[[B]]', [\"[[B]]\"]]", "['[[Left]]', [\"[[Right]]\"]]", 1)
	if err != nil || string(got) != want {
		t.Fatalf("rewrite = %q, %v, want %q", got, err, want)
	}
}

func TestRewriteFrontmatterCandidateRewritesQuotedScalarsOnly(t *testing.T) {
	content := "---\n関連: \"[[B#Heading|表示]]\" # [[B]] comment\nlist:\n  - '[[B]]'\nflow: [\"[[B]]\", \"[[B]]\"]\n\"関連[[B]]\": \"other\"\nbare: [[B]]\nblock: |\n  [[B]]\ntags: \"[[B]]\"\n---\n[[B]]\n"
	rewrites := []rewriteEntry{
		plannedFrontmatterRewrite("[[B#Heading|表示]]", "[[C#Heading|表示]]", 2),
		plannedFrontmatterRewrite("[[B]]", "[[C]]", 4),
		plannedFrontmatterRewrite("[[B]]", "[[C]]", 5),
		plannedFrontmatterRewrite("[[B]]", "[[C]]", 5),
	}
	got, err := rewriteFrontmatterCandidate([]byte(content), rewrites)
	if err != nil {
		t.Fatalf("rewriteFrontmatterCandidate: %v", err)
	}
	want := strings.ReplaceAll(content, "[[B#Heading|表示]]", "[[C#Heading|表示]]")
	want = strings.Replace(want, "  - '[[B]]'", "  - '[[C]]'", 1)
	want = strings.Replace(want, "flow: [\"[[B]]\", \"[[B]]\"]", "flow: [\"[[C]]\", \"[[C]]\"]", 1)
	if string(got) != want {
		t.Fatalf("candidate:\n%s\nwant:\n%s", got, want)
	}
	if len(rewrites) != 4 || rewrites[0].rawLink != "[[B#Heading|表示]]" {
		t.Fatal("candidate generation changed its inputs")
	}
}

func TestRewriteFrontmatterCandidatePreservesUnicodeBreaksInQuotedLabel(t *testing.T) {
	for _, tc := range []struct{ name, separator, quote string }{
		{"LS in single quotes", "\u2028", "'"},
		{"PS in double quotes", "\u2029", `"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := "[[/Old|first" + tc.separator + "second]]"
			replacement := "[[New|first" + tc.separator + "second]]"
			content := "---\r\n関連: " + tc.quote + old + tc.quote + " # keep\r\n---\r\n"
			want := strings.Replace(content, old, replacement, 1)
			got, err := rewriteFrontmatterCandidate([]byte(content), []rewriteEntry{
				plannedFrontmatterRewrite(old, replacement, 2),
			})
			if err != nil || string(got) != want {
				t.Fatalf("rewrite = %q, %v, want %q", got, err, want)
			}
		})
	}
}

func TestRewriteFrontmatterCandidateRejectsUnsupportedSourceDifferences(t *testing.T) {
	for _, content := range []string{
		"---\nref: \"\\u005b\\u005bB\\u005d\\u005d\"\n---\n",
		"---\nref: '[[B''s]]'\n---\n",
		"---\nref: \"[[B]]\n  more\"\n---\n",
	} {
		t.Run(strings.Split(content, "\n")[1], func(t *testing.T) {
			original := []byte(content)
			_, err := rewriteFrontmatterCandidate(original, []rewriteEntry{plannedFrontmatterRewrite("[[B]]", "[[C]]", 2)})
			if err == nil {
				t.Fatalf("error = %v, want correspondence rejection", err)
			}
			if string(original) != content {
				t.Fatal("input changed after rejected candidate")
			}
		})
	}
}

func TestRewriteFrontmatterCandidateIgnoresUnplannedLossyScalar(t *testing.T) {
	content := "---\nsafe: \"[[B]]\"\nencoded: \"\\u005b\\u005bIgnored\\u005d\\u005d\"\n---\n"
	got, err := rewriteFrontmatterCandidate([]byte(content), []rewriteEntry{plannedFrontmatterRewrite("[[B]]", "[[C]]", 2)})
	if err != nil {
		t.Fatalf("rewriteFrontmatterCandidate: %v", err)
	}
	if want := "---\nsafe: \"[[C]]\"\nencoded: \"\\u005b\\u005bIgnored\\u005d\\u005d\"\n---\n"; string(got) != want {
		t.Fatalf("candidate = %q, want %q", got, want)
	}
}

func TestRewriteFrontmatterCandidateWithTaggedScalar(t *testing.T) {
	for _, quote := range []string{`"`, `'`} {
		t.Run(quote, func(t *testing.T) {
			content := "---\nsafe: \"[[B]]\"\ntagged: !!str " + quote + "[[Ignored]]" + quote + "\n---\n"
			original := []byte(content)
			got, err := rewriteFrontmatterCandidate(original, []rewriteEntry{plannedFrontmatterRewrite("[[B]]", "[[C]]", 2)})
			if err != nil {
				t.Fatalf("rewrite with unplanned tagged scalar: %v", err)
			}
			if want := strings.Replace(content, "[[B]]", "[[C]]", 1); string(got) != want {
				t.Fatalf("candidate = %q, want %q", got, want)
			}
			got, err = rewriteFrontmatterCandidate(original, []rewriteEntry{plannedFrontmatterRewrite("[[Ignored]]", "[[C]]", 3)})
			if err == nil || !strings.Contains(err.Error(), "correspondence") || got != nil {
				t.Fatalf("candidate = %q, error = %v, want correspondence rejection", got, err)
			}
			if string(original) != content {
				t.Fatal("input changed after rejected candidate")
			}
		})
	}
}

func TestRewriteFrontmatterCandidateRejectsInvalidPlansAndDoesNotChain(t *testing.T) {
	content := "---\nref: [\"[[B]]\", \"[[C]]\"]\n---\n"
	got, err := rewriteFrontmatterCandidate([]byte(content), []rewriteEntry{
		plannedFrontmatterRewrite("[[B]]", "[[C]]", 2),
		plannedFrontmatterRewrite("[[C]]", "[[D]]", 2),
	})
	if err != nil {
		t.Fatalf("rewriteFrontmatterCandidate: %v", err)
	}
	if want := "---\nref: [\"[[C]]\", \"[[D]]\"]\n---\n"; string(got) != want {
		t.Fatalf("candidate = %q, want %q", got, want)
	}
	_, err = rewriteFrontmatterCandidate([]byte(content), []rewriteEntry{plannedFrontmatterRewrite("[[B]]", "[[C]]", 2), plannedFrontmatterRewrite("[[B]]", "[[C]]", 2)})
	var missing *missingRewriteLink
	if !errors.As(err, &missing) {
		t.Fatalf("error = %v, want excess-plan rejection", err)
	}
}

func TestRewriteFrontmatterCandidateRewritesDuplicateArrayElements(t *testing.T) {
	content := "---\nref: [\"[[B]]\", \"[[B]]\"]\n---\n"
	got, err := rewriteFrontmatterCandidate([]byte(content), []rewriteEntry{
		plannedFrontmatterRewrite("[[B]]", "[[Longer]]", 2),
		plannedFrontmatterRewrite("[[B]]", "[[C]]", 2),
	})
	if err != nil {
		t.Fatalf("rewriteFrontmatterCandidate: %v", err)
	}
	if want := "---\nref: [\"[[Longer]]\", \"[[C]]\"]\n---\n"; string(got) != want {
		t.Fatalf("candidate = %q, want %q", got, want)
	}
}

func TestRewriteFrontmatterCandidateDoesNotInspectInvalidFrontmatterForBodyOnlyPlan(t *testing.T) {
	content := []byte("---\ninvalid: [\n---\n[[B]]\n")
	plan := []rewriteEntry{{linkType: linkmodel.Wikilink, rawLink: "[[B]]", newRawLink: "[[C]]", lineStart: 4}}
	got, err := rewriteFrontmatterCandidate(content, plan)
	if err != nil {
		t.Fatalf("rewriteFrontmatterCandidate: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("candidate = %q, want unchanged", got)
	}
	if plan[0].rawLink != "[[B]]" || plan[0].newRawLink != "[[C]]" {
		t.Fatal("candidate generation changed the body plan")
	}
}
