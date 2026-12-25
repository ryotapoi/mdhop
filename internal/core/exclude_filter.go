package core

import (
	"strings"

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

	for i, p := range paths {
		paths[i] = vaultpath.Normalize(p).String()
	}
	normalizedTags := make([]string, len(tags))
	for i, t := range tags {
		normalizedTags[i] = vaultpath.MatchKey(withTagPrefix(t))
	}

	return &ExcludeFilter{
		PathGlobs: paths,
		Tags:      normalizedTags,
	}, nil
}

func withTagPrefix(name string) string {
	if strings.HasPrefix(name, "#") {
		return name
	}
	return "#" + name
}

func (ef *ExcludeFilter) PathExcludeSQL(alias string) (string, []any) {
	if ef == nil {
		return "", nil
	}
	return pathExcludeSQL(alias, ef.PathGlobs)
}

func (ef *ExcludeFilter) Matches(info NodeInfo) bool {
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
