package core

import (
	"fmt"
	"slices"

	"github.com/ryotapoi/mdhop/internal/indexdb"
)

type MetaValidateOptions struct {
	Require []string
	Path    []string
	Exclude []string
}

type MetaViolationReason string

const (
	ReasonMissing MetaViolationReason = "missing"
	ReasonType    MetaViolationReason = "type"
	ReasonEnum    MetaViolationReason = "enum"
)

type MetaViolation struct {
	SourcePath string
	Key        string
	Value      string
	Line       int
	Reason     MetaViolationReason
}

type MetaValidateResult struct {
	Violations []MetaViolation
}

func MetaValidate(vaultPath string, opts MetaValidateOptions, locations ...Locations) (*MetaValidateResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).MetaValidate(opts)
}

func (v ConfiguredVault) MetaValidate(opts MetaValidateOptions) (*MetaValidateResult, error) {
	locations := v.locations
	if slices.Contains(opts.Require, "") {
		return nil, fmt.Errorf("--require: empty key is not allowed")
	}
	if err := validateGlobPatterns(opts.Path); err != nil {
		return nil, err
	}
	if err := validateGlobPatterns(opts.Exclude); err != nil {
		return nil, err
	}

	cfg, err := v.loadConfig()
	if err != nil {
		return nil, err
	}

	typedKeys := make(map[string]MetaTypeInfo)
	for key, info := range cfg.Meta.Types {
		if info.Name != MetaTypeString {
			typedKeys[key] = info
		}
	}
	if len(opts.Require) == 0 && len(cfg.Meta.Profiles) == 0 && len(typedKeys) == 0 {
		return nil, fmt.Errorf("nothing to check (give --require, declare meta.profiles, or declare meta.types)")
	}

	tx, closeIndex, err := openReadIndex(v.vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	defer closeIndex()

	ef := &ExcludeFilter{PathGlobs: opts.Exclude}
	filterSQL, filterArgs := pathIncludeSQL("n.path", opts.Path)
	exclSQL, exclArgs := ef.PathExcludeSQL("n.path")
	filterSQL += exclSQL
	filterArgs = append(filterArgs, exclArgs...)

	result := &MetaValidateResult{}

	if len(opts.Require) > 0 {
		if err := validateRequired(tx, opts.Require, filterSQL, filterArgs, result); err != nil {
			return nil, err
		}
	} else {
		if err := validateRequiredProfiles(tx, cfg.Meta.Profiles, filterSQL, filterArgs, result); err != nil {
			return nil, err
		}
	}
	if err := validateTypes(tx, typedKeys, filterSQL, filterArgs, result); err != nil {
		return nil, err
	}
	deduplicateMetaViolations(result)
	return result, nil
}

func validateRequired(db indexdb.Querier, require []string, filterSQL string, filterArgs []any, result *MetaValidateResult) error {
	for _, key := range require {
		if err := validateRequiredKey(db, key, filterSQL, filterArgs, result); err != nil {
			return err
		}
	}
	return nil
}

func validateRequiredProfiles(db indexdb.Querier, profiles []MetaRequireProfile, baseSQL string, baseArgs []any, result *MetaValidateResult) error {
	for _, profile := range profiles {
		filterSQL := baseSQL
		filterArgs := append([]any{}, baseArgs...)
		if profile.Path != "" {
			profileSQL, profileArgs := pathIncludeSQL("n.path", []string{profile.Path})
			filterSQL += profileSQL
			filterArgs = append(filterArgs, profileArgs...)
		}
		if err := validateRequired(db, profile.Require, filterSQL, filterArgs, result); err != nil {
			return err
		}
	}
	return nil
}

func validateRequiredKey(db indexdb.Querier, key string, filterSQL string, filterArgs []any, result *MetaValidateResult) error {
	query := `SELECT n.path
		FROM nodes n
		WHERE n.type=` + indexdb.NoteType + ` AND n.exists_flag=1` + filterSQL + `
		  AND NOT EXISTS (SELECT 1 FROM meta m WHERE m.node_id = n.id AND m.key = ?)
		ORDER BY n.path`
	args := append(append([]any{}, filterArgs...), key)
	rows, err := db.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return err
		}
		result.Violations = append(result.Violations, MetaViolation{
			SourcePath: path,
			Key:        key,
			Line:       1,
			Reason:     ReasonMissing,
		})
	}
	return rows.Err()
}

func deduplicateMetaViolations(result *MetaValidateResult) {
	if len(result.Violations) < 2 {
		return
	}
	seen := make(map[MetaViolation]bool, len(result.Violations))
	deduped := result.Violations[:0]
	for _, v := range result.Violations {
		if seen[v] {
			continue
		}
		seen[v] = true
		deduped = append(deduped, v)
	}
	result.Violations = deduped
}

func validateTypes(db indexdb.Querier, typedKeys map[string]MetaTypeInfo, filterSQL string, filterArgs []any, result *MetaValidateResult) error {
	if len(typedKeys) == 0 {
		return nil
	}
	const query = `SELECT n.path, m.key, m.value, m.line, COALESCE(m.value_type,'')
		FROM meta m
		JOIN nodes n ON n.id = m.node_id
		WHERE n.type=` + indexdb.NoteType + ` AND n.exists_flag=1`
	rows, err := indexdb.QuerySelectedMeta(db, query, filterSQL, filterArgs, typedKeys)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var path, key, value, storedType string
		var line int
		if err := rows.Scan(&path, &key, &value, &line, &storedType); err != nil {
			return err
		}
		info, ok := typedKeys[key]
		if !ok {
			continue
		}
		if storedType == string(info.Name) {
			continue
		}
		reason := ReasonType
		if info.Name == MetaTypeOrdered {
			reason = ReasonEnum
		}
		result.Violations = append(result.Violations, MetaViolation{
			SourcePath: path,
			Key:        key,
			Value:      value,
			Line:       line,
			Reason:     reason,
		})
	}
	return rows.Err()
}
