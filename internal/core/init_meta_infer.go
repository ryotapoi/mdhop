package core

import (
	"sort"
	"strings"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

const (
	inferThresholdPercent = 80
	orderedMaxCardinality = 10
	uniqueSetCutoff       = 20
	maxSampleValues       = 5
)

type keyStats struct {
	total        int
	dateMatch    int
	numberMatch  int
	semverMatch  int
	samples      []string
	uniqueValues boundedUniqueValues
}

type InferredMeta struct {
	Key          string
	InferredType MetaTypeName
	TotalValues  int
	MatchCount   int
	SampleValues []string
	UniqueValues Selection[[]string]
	UniqueCount  distinctValueCount
}

type boundedUniqueValues struct {
	byValue  map[string]struct{}
	exceeded bool
}

func (values *boundedUniqueValues) add(value string) {
	if values.exceeded {
		return
	}
	if values.byValue == nil {
		values.byValue = make(map[string]struct{})
	}
	values.byValue[value] = struct{}{}
	if len(values.byValue) > uniqueSetCutoff {
		values.byValue = nil
		values.exceeded = true
	}
}

func (values boundedUniqueValues) count() distinctValueCount {
	return distinctValueCount{count: len(values.byValue), exceeded: values.exceeded}
}

type distinctValueCount struct {
	count    int
	exceeded bool
}

func (count distinctValueCount) Exact() (int, bool) {
	return count.count, !count.exceeded
}

func looksLikeDate(v string) bool {
	_, warning := normalizeDate(v)
	return warning == ""
}

func looksLikeNumber(v string) bool {
	_, warning := normalizeNumber(v)
	return warning == ""
}

func looksLikeSemver(v string) bool {
	_, warning := normalizeSemver(v)
	return warning == ""
}

func inferType(key string, stats *keyStats) InferredMeta {
	result := InferredMeta{
		Key:          key,
		InferredType: MetaTypeString,
		TotalValues:  stats.total,
		SampleValues: stats.samples,
		UniqueCount:  stats.uniqueValues.count(),
	}

	if count, exact := result.UniqueCount.Exact(); exact && count <= orderedMaxCardinality {
		vals := make([]string, 0, count)
		for v := range stats.uniqueValues.byValue {
			vals = append(vals, v)
		}
		sort.Strings(vals)
		result.UniqueValues = Select(vals)
	}

	if stats.total == 0 {
		return result
	}

	type candidate struct {
		name  MetaTypeName
		count int
	}
	candidates := []candidate{
		{MetaTypeDate, stats.dateMatch},
		{MetaTypeNumber, stats.numberMatch},
		{MetaTypeSemver, stats.semverMatch},
	}

	bestName := MetaTypeString
	bestCount := 0
	for _, c := range candidates {
		if c.count*100/stats.total >= inferThresholdPercent && c.count > bestCount {
			bestName = c.name
			bestCount = c.count
		}
	}

	result.InferredType = bestName
	result.MatchCount = bestCount
	return result
}

// skipKeys are well-known frontmatter keys that should not be type-inferred.
var skipKeys = map[string]bool{
	"tags":    true,
	"aliases": true,
}

func scanMetaTypes(vaultPath string, cfg Config, locations ...Locations) (map[string]InferredMeta, error) {
	files, err := collectIndexFreeMarkdown(vaultPath, locations)
	if err != nil {
		return nil, err
	}
	if err := validateGlobPatterns(cfg.Build.ExcludePaths); err != nil {
		return nil, err
	}
	files = filterBuildExcludes(files, cfg.Build.ExcludePaths)
	diskPaths := newVaultDiskPathResolver(vaultPath)

	statsMap := make(map[string]*keyStats)

	for _, rel := range files {
		fullPath, err := diskPaths.existingPath(rel)
		if err != nil {
			return nil, err
		}
		content, err := disk.ReadFile(fullPath)
		if err != nil {
			return nil, err
		}
		lines := strings.Split(string(content), "\n")
		end := linkparse.FrontmatterEnd(lines)
		if end < 0 {
			continue
		}
		fm := linkparse.ParseFrontmatter(lines[:end+1], nil, linkmodel.WikilinkOff)
		for _, entry := range fm.Meta {
			if skipKeys[entry.Key] {
				continue
			}
			v := entry.Value
			ks, ok := statsMap[entry.Key]
			if !ok {
				ks = &keyStats{}
				statsMap[entry.Key] = ks
			}

			// Skip empty values from stats (excluded from denominator)
			if v == "" {
				continue
			}

			ks.total++

			if looksLikeDate(v) {
				ks.dateMatch++
			}
			if looksLikeNumber(v) {
				ks.numberMatch++
			}
			if looksLikeSemver(v) {
				ks.semverMatch++
			}

			if len(ks.samples) < maxSampleValues {
				ks.samples = append(ks.samples, v)
			}

			ks.uniqueValues.add(v)
		}
	}

	result := make(map[string]InferredMeta, len(statsMap))
	for key, ks := range statsMap {
		result[key] = inferType(key, ks)
	}
	return result, nil
}
