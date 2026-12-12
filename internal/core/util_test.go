package core

import (
	"reflect"
	"testing"

	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func TestCountLines(t *testing.T) {
	tests := []struct {
		content string
		want    int
	}{
		{"", 0},
		{"a", 1},
		{"a\n", 1},
		{"a\nb", 2},
		{"a\nb\n", 2},
		{"a\nb\nc\n", 3},
		{"\n", 1},
		{"\n\n", 2},
		{"---\ntitle: x\n---\n# h\n", 4},
	}
	for _, tt := range tests {
		if got := countLines(tt.content); got != tt.want {
			t.Errorf("countLines(%q) = %d, want %d", tt.content, got, tt.want)
		}
	}
}

func TestNeedsLeadingSlash(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"A.md", true},
		{"sub/A.md", false},
		{"sub/deep/A.md", false},
		{"README.md", true},
	}
	for _, tt := range tests {
		if got := vaultpath.NeedsLeadingSlash(tt.path); got != tt.want {
			t.Errorf("vaultpath.NeedsLeadingSlash(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

func TestIsAmbiguousBasenameLink(t *testing.T) {
	tests := []struct {
		name          string
		target        string
		notes, assets []string
		want          bool
	}{
		{name: "unique note", target: "A", notes: []string{"sub/A.md"}},
		{name: "missing basename", target: "A"},
		{name: "empty target", target: "", notes: []string{"sub/A.md"}},
		{name: "duplicates with root file", target: "A", notes: []string{"A.md", "sub/A.md"}},
		{name: "duplicates without root file", target: "A", notes: []string{"x/A.md", "y/A.md"}, want: true},
		{name: "case and NFC insensitive target", target: "Cafe\u0301", notes: []string{"x/CAF\u00c9.md", "y/caf\u00e9.md"}, want: true},
		{name: "unique note wins over ambiguous assets", target: "A", notes: []string{"sub/A.md"}, assets: []string{"x/A", "y/A"}},
		{name: "ambiguous assets", target: "image.png", assets: []string{"x/image.png", "y/image.png"}, want: true},
		{name: "ambiguous assets with root asset", target: "image.png", assets: []string{"image.png", "y/image.png"}},
		{name: "unique asset", target: "image.png", assets: []string{"x/image.png"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isAmbiguousBasenameLink(tt.target, newResolveMaps(testLogicalPaths(tt.notes...), testLogicalPaths(tt.assets...)))
			if got != tt.want {
				t.Errorf("isAmbiguousBasenameLink(%q) = %v, want %v", tt.target, got, tt.want)
			}
		})
	}
}

func TestAmbiguousCandidates(t *testing.T) {
	tests := []struct {
		name          string
		target        string
		notes, assets []string
		want          []string
	}{
		{name: "notes sorted", target: "B", notes: []string{"z/B.md", "a/B.md", "m/B.md", "a/Other.md"}, assets: []string{"x/B"}, want: []string{"a/B.md", "m/B.md", "z/B.md"}},
		{name: "assets sorted", target: "image.png", assets: []string{"sub2/image.png", "sub1/image.png"}, want: []string{"sub1/image.png", "sub2/image.png"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ambiguousCandidates(tt.target, newResolveMaps(testLogicalPaths(tt.notes...), testLogicalPaths(tt.assets...)))
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ambiguousCandidates(%q) = %v, want %v", tt.target, got, tt.want)
			}
		})
	}
}
