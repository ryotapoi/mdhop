package core

import (
	"reflect"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"
)

func TestCollectHeadings(t *testing.T) {
	content := "---\ntitle: x\n---\n" +
		"# Top\n" +
		"Some text\n" +
		"## Sub Section\n" +
		"```\n# Not a heading (in fence)\n```\n" +
		"### Deep\n" +
		"## API `v2` Reference\n" +
		"###### Six\n" +
		"  ## Indented\n" +
		"#NoSpace is not a heading\n" +
		"####### Too many hashes\n" +
		"#\n" +
		"## \n"
	got := linkparse.Headings(content)
	want := []string{"Top", "Sub Section", "Deep", "API `v2` Reference", "Six", "Indented"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("collectHeadings = %v, want %v", got, want)
	}
}

func TestCollectHeadingsCodeFenceDelimiters(t *testing.T) {
	content := "# Before\n" +
		"~~~~\n" +
		"# Hidden\n" +
		"~~~\n" +
		"# Still Hidden\n" +
		"````\n" +
		"# Also Hidden\n" +
		"~~~~ trailing\n" +
		"# Hidden Until Close\n" +
		"~~~~  \n" +
		"# After\n"
	got := linkparse.Headings(content)
	want := []string{"Before", "After"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("collectHeadings = %v, want %v", got, want)
	}
}

func TestNormalizeAnchor(t *testing.T) {
	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{"#Heading", "Heading", true},
		{"#My Section", "My Section", true},
		{"#heading!", "heading", true},
		{"#heading?", "heading", true},
		{"#A, B & C", "A B C", true},
		{"#  spaced  out  ", "spaced out", true},
		{"#café", "café", true},
		{"#Top", "Top", true},
		{"#^block-id", "", false},
	}
	for _, tt := range tests {
		got, ok := linkparse.Anchor(tt.in)
		if ok != tt.ok || (ok && got != tt.want) {
			t.Errorf("normalizeAnchor(%q) = (%q, %v), want (%q, %v)", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestNormalizeAnchor_HeadingMatchesFragment(t *testing.T) {
	h := linkparse.HeadingText("Setup & Config")
	f, _ := linkparse.Anchor("#Setup and Config")
	if h == f {
		t.Errorf("expected differing text (and vs &) to differ: %q vs %q", h, f)
	}
	h2 := linkparse.HeadingText("Setup, Config")
	f2, _ := linkparse.Anchor("#Setup Config")
	if h2 != f2 {
		t.Errorf("expected punctuation-only difference to match: %q vs %q", h2, f2)
	}
	hc := linkparse.HeadingText("API `v2` Reference")
	fc, _ := linkparse.Anchor("#API v2 Reference")
	if hc != fc {
		t.Errorf("expected inline-code heading to match fragment: %q vs %q", hc, fc)
	}
	hp := linkparse.HeadingText("^Config")
	fp, ok := linkparse.Anchor("#Config")
	if hp != "Config" || !ok || hp != fp {
		t.Errorf("expected caret heading to match fragment: %q vs (%q, %v)", hp, fp, ok)
	}
}
