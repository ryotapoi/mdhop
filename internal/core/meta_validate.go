// meta_validate.go implements schema-conformance checks for frontmatter:
// required keys plus declared type and enum constraints. Reference-existence
// checks for frontmatter values belong to meta_check.go per ADR 0043.
package core

import (
	"fmt"
	"slices"
)

// MetaValidateOptions controls meta-validate behavior.
type MetaValidateOptions struct {
	Require []string // keys that must be present with a non-empty value
	Path    []string // include globs for source notes (empty = all)
	Exclude []string // exclude globs for source notes
}

// MetaViolationReason classifies a schema violation.
type MetaViolationReason string

const (
	// ReasonMissing: a --require key has no non-empty value on the note.
	ReasonMissing MetaViolationReason = "missing"
	// ReasonType: the value cannot be parsed as its declared meta.types type
	// (date/number/semver).
	ReasonType MetaViolationReason = "type"
	// ReasonEnum: the value is not one of the declared ordered values.
	ReasonEnum MetaViolationReason = "enum"
)

// MetaViolation is a single meta-validate finding.
type MetaViolation struct {
	SourcePath string              // note holding (or missing) the key
	Key        string              // frontmatter key
	Value      string              // offending value ("" for missing)
	Line       int                 // 1-based file line where the value starts (1 for missing)
	Reason     MetaViolationReason // why it failed
}

// MetaValidateResult holds meta-validate findings.
type MetaValidateResult struct {
	Violations []MetaViolation
}

// MetaValidate checks that frontmatter conforms to the declared schema:
// required keys are present (--require) and typed keys (meta.types) hold values
// that parse as their declared type / belong to their ordered value list.
//
// Empty and null frontmatter values are dropped at index time, so a --require
// key written with no value is reported as "missing" (same defect as an absent
// key from the user's point of view).
//
// Type/enum checks read the value_type stored at index time, so the DB must be
// up to date with the current meta.types declarations: changing meta.types
// without rebuilding makes a newly typed key report every value as a type/enum
// violation. This follows mdhop's "rebuild the DB on change" model
// (docs/requirements.md), the same assumption every read command relies on.
func MetaValidate(vaultPath string, opts MetaValidateOptions, locations ...Locations) (*MetaValidateResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).MetaValidate(opts)
}

// MetaValidate uses the configuration selected for this command.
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

	// Typed keys worth checking: those whose declared type is not plain string.
	// String/undeclared keys carry no type or enum constraint.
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

// validateRequired reports a "missing" violation for every note (matching the
// path filter) that has no non-empty value for a required key.
func validateRequired(db dbExecer, require []string, filterSQL string, filterArgs []any, result *MetaValidateResult) error {
	for _, key := range require {
		if err := validateRequiredKey(db, key, filterSQL, filterArgs, result); err != nil {
			return err
		}
	}
	return nil
}

func validateRequiredProfiles(db dbExecer, profiles []MetaRequireProfile, baseSQL string, baseArgs []any, result *MetaValidateResult) error {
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

func validateRequiredKey(db dbExecer, key string, filterSQL string, filterArgs []any, result *MetaValidateResult) error {
	query := `SELECT n.path
		FROM nodes n
		WHERE n.type='note' AND n.exists_flag=1` + filterSQL + `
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

// validateTypes reports type/enum violations for typed keys. A value violates
// its declared type when it fails normalization at index time: insertMetaEntries
// stores value_type=string on normalization failure, so a stored value_type that
// differs from the declared type marks the offending value.
func validateTypes(db dbExecer, typedKeys map[string]MetaTypeInfo, filterSQL string, filterArgs []any, result *MetaValidateResult) error {
	if len(typedKeys) == 0 {
		return nil
	}
	query := `SELECT n.path, m.key, m.value, m.line, COALESCE(m.value_type,'')
		FROM meta m
		JOIN nodes n ON n.id = m.node_id
		WHERE n.type='note' AND n.exists_flag=1` + filterSQL + `
		ORDER BY n.path, m.key, m.value, m.line`
	rows, err := db.Query(query, filterArgs...)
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
			continue // normalized successfully → conforms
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
