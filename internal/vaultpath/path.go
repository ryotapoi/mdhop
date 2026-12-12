package vaultpath

import (
	"database/sql/driver"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

type Path struct {
	normalized string
}

func Normalize(path string) Path {
	clean := filepath.ToSlash(filepath.Clean(path))
	return Path{NFC(strings.TrimPrefix(clean, "./"))}
}

func NFC(text string) string {
	return norm.NFC.String(text)
}

func MatchKey(text string) string {
	return NFC(strings.ToLower(NFC(text)))
}

func (p Path) String() string {
	return p.normalized
}

func (p Path) Value() (driver.Value, error) {
	return p.normalized, nil
}

func (p *Path) Scan(src any) error {
	path, ok := src.(string)
	if !ok {
		return fmt.Errorf("invalid stored vault path: %T", src)
	}
	*p = Normalize(path)
	return nil
}

func Sort(paths []Path) {
	slices.SortFunc(paths, func(a, b Path) int {
		return strings.Compare(a.normalized, b.normalized)
	})
}

func Basename(path string) string {
	base := filepath.Base(path)
	return NFC(strings.TrimSuffix(base, filepath.Ext(base)))
}

func TrimMarkdownExtension(path string) string {
	if strings.HasSuffix(strings.ToLower(path), ".md") {
		return path[:len(path)-3]
	}
	return path
}

func NeedsLeadingSlash(path string) bool {
	return !strings.Contains(path, "/")
}
