package core

import (
	"fmt"
	"strings"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type ExcludeFilter struct {
	PathGlobs []string
	Tags      []string
}

func NewExcludeFilter(cfg ExcludeConfig, cliPaths, cliTags []string) (*ExcludeFilter, error) {
	paths := make([]string, 0, len(cfg.Paths)+len(cliPaths))
	paths = append(paths, cfg.Paths...)
	paths = append(paths, cliPaths...)
	tags := make([]string, 0, len(cfg.Tags)+len(cliTags))
	tags = append(tags, cfg.Tags...)
	tags = append(tags, cliTags...)

	if err := validateGlobPatterns(paths); err != nil {
		return nil, err
	}

	if len(paths) == 0 && len(tags) == 0 {
		return nil, nil
	}

	normalizedTags := make([]string, len(tags))
	for i, t := range tags {
		if !strings.HasPrefix(t, "#") {
			t = "#" + t
		}
		normalizedTags[i] = vaultpath.MatchKey(t)
	}

	return &ExcludeFilter{
		PathGlobs: paths,
		Tags:      normalizedTags,
	}, nil
}

func (ef *ExcludeFilter) PathExcludeSQL(alias string) (string, []any) {
	if ef == nil || len(ef.PathGlobs) == 0 {
		return "", nil
	}
	globs, args := indexdb.PathGlob(alias, ef.PathGlobs)
	return fmt.Sprintf(" AND (%s IS NULL OR NOT (%s))", alias, globs), args
}

func (ef *ExcludeFilter) IsViaExcluded(info NodeInfo) bool {
	if ef == nil {
		return false
	}
	switch info.Type {
	case linkmodel.NodeTypeTag:
		lower := vaultpath.MatchKey(info.Name)
		for _, t := range ef.Tags {
			if t == lower {
				return true
			}
		}
	case linkmodel.NodeTypeNote, linkmodel.NodeTypeAsset:
		for _, g := range ef.PathGlobs {
			if globMatch(g, info.Path) {
				return true
			}
		}
	}
	return false
}
