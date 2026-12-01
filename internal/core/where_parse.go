package core

import (
	"strings"
	"time"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
)

// WhereOp represents a comparison operator for --where conditions.
type WhereOp int

const (
	WhereOpEq        WhereOp = iota // =
	WhereOpNeq                      // !=
	WhereOpLike                     // ~
	WhereOpGt                       // >
	WhereOpLt                       // <
	WhereOpGte                      // >=
	WhereOpLte                      // <=
	WhereOpExists                   // key only (no operator)
	WhereOpNotExists                // key NOT EXISTS
)

// WhereCond represents a single where condition.
type WhereCond struct {
	Key          string
	CoalesceKeys []string
	Op           WhereOp
	Value        string // normalized sort_value for =, !=, >, <, >=, <=; raw pattern for ~; empty for EXISTS
	valueType    string // value_type for type-guarded comparisons (>, <, >=, <=)
	keyValues    map[string]whereValue
}

type whereValue struct {
	value     string
	valueType string
}

// WhereClause holds parsed where conditions.
type WhereClause struct {
	Conditions []WhereCond   // each condition is ANDed
	OrGroups   [][]WhereCond // from || --where flags (each group = any OR)
}

// operatorTable lists operators in priority order (longest first).
var operatorTable = []struct {
	str string
	op  WhereOp
}{
	{"!=", WhereOpNeq},
	{">=", WhereOpGte},
	{"<=", WhereOpLte},
	{"=", WhereOpEq},
	{"~", WhereOpLike},
	{">", WhereOpGt},
	{"<", WhereOpLt},
}

// ParseWhere parses a list of where expressions into a WhereClause.
// Empty input returns (nil, nil).
// Expressions containing " && " add each condition to the ANDed conditions.
// Expressions containing " || " are split into OR groups. Mixing both
// separators in one expression is rejected because --where has no precedence
// or parentheses support.
func ParseWhere(exprs []string, metaCfg MetaConfig) (*WhereClause, error) {
	if len(exprs) == 0 {
		return nil, nil
	}

	var conds []WhereCond
	var orGroups [][]WhereCond
	for _, expr := range exprs {
		hasAnd := strings.Contains(expr, " && ")
		hasOr := strings.Contains(expr, " || ")
		if hasAnd && hasOr {
			return nil, diagnostic.Errorf("where: cannot mix && and || in one expression %q", expr)
		}

		switch {
		case hasAnd:
			group, err := parseWhereGroup(expr, "&&", metaCfg)
			if err != nil {
				return nil, err
			}
			conds = append(conds, group...)
		case hasOr:
			group, err := parseWhereGroup(expr, "||", metaCfg)
			if err != nil {
				return nil, err
			}
			orGroups = append(orGroups, group)
		default:
			c, err := parseOneWhere(expr, metaCfg)
			if err != nil {
				return nil, err
			}
			conds = append(conds, c)
		}
	}
	return &WhereClause{Conditions: conds, OrGroups: orGroups}, nil
}

func parseWhereGroup(expr, separator string, metaCfg MetaConfig) ([]WhereCond, error) {
	var group []WhereCond
	for _, p := range strings.Split(expr, " "+separator+" ") {
		if strings.TrimSpace(p) == "" {
			return nil, diagnostic.Errorf("where: empty condition in %s expression %q", separator, expr)
		}
		c, err := parseOneWhere(p, metaCfg)
		if err != nil {
			return nil, err
		}
		group = append(group, c)
	}
	return group, nil
}

func parseOneWhere(expr string, metaCfg MetaConfig) (WhereCond, error) {
	trimmedExpr := strings.TrimSpace(expr)

	// Select the leftmost operator; table order breaks ties (longest first).
	operatorIndex, idx := -1, -1
	for i, ot := range operatorTable {
		pos := strings.Index(expr, ot.str)
		if pos >= 0 && (idx < 0 || pos < idx) {
			operatorIndex, idx = i, pos
		}
	}
	if operatorIndex >= 0 {
		ot := operatorTable[operatorIndex]
		key := strings.TrimSpace(expr[:idx])
		rawValue := expr[idx+len(ot.str):]

		key, coalesceKeys, err := parseWhereKey(key, trimmedExpr)
		if err != nil {
			return WhereCond{}, err
		}
		if rawValue == "" {
			return WhereCond{}, diagnostic.Errorf("where: empty value in %q", trimmedExpr)
		}

		if ot.op == WhereOpLike {
			// LIKE patterns may have meaningful leading/trailing whitespace —
			// preserve the raw value as-is (only the key gets trimmed, to
			// support "coalesce(a, b) ~pattern" spacing).
			return WhereCond{Key: key, CoalesceKeys: coalesceKeys, Op: ot.op, Value: rawValue}, nil
		}

		value := strings.TrimSpace(rawValue)
		if value == "" {
			return WhereCond{}, diagnostic.Errorf("where: empty value in %q", trimmedExpr)
		}

		sortValue, valueType, keyValues, err := normalizeWhereValue(key, coalesceKeys, value, metaCfg)
		if err != nil {
			return WhereCond{}, err
		}
		return WhereCond{Key: key, CoalesceKeys: coalesceKeys, Op: ot.op, Value: sortValue, valueType: valueType, keyValues: keyValues}, nil
	}

	if key, ok := parseNotExistsWhere(trimmedExpr); ok {
		key, coalesceKeys, err := parseWhereKey(key, trimmedExpr)
		if err != nil {
			return WhereCond{}, err
		}
		return WhereCond{Key: key, CoalesceKeys: coalesceKeys, Op: WhereOpNotExists, Value: ""}, nil
	}

	key, coalesceKeys, err := parseWhereKey(trimmedExpr, trimmedExpr)
	if err != nil {
		return WhereCond{}, err
	}
	return WhereCond{Key: key, CoalesceKeys: coalesceKeys, Op: WhereOpExists, Value: ""}, nil
}

func normalizeWhereValue(key string, coalesceKeys []string, value string, metaCfg MetaConfig) (string, string, map[string]whereValue, error) {
	// Relative date tokens (today, today-90d, ...) are sugar for an absolute
	// date literal on the right-hand side. Range comparisons also carry a
	// value_type="date" guard, so undeclared keys keep the existing single-key
	// behavior: their string-stored values are skipped rather than coerced.
	expandedValue := value
	forceDate := false
	if expanded, ok := ExpandRelativeDate(value, time.Now()); ok {
		expandedValue = expanded
		forceDate = true
	}

	keys := coalesceKeys
	if len(keys) == 0 {
		keys = []string{key}
	}
	keyValues := make(map[string]whereValue, len(keys))
	normalizedByType := make(map[string]whereValue)
	for _, k := range keys {
		typeInfo, _ := metaCfg.LookupType(k)
		if forceDate {
			typeInfo = MetaTypeInfo{Name: MetaTypeDate}
		}
		cacheKey := metaTypeCacheKey(typeInfo)
		kv, ok := normalizedByType[cacheKey]
		if !ok {
			sortValue, warning := NormalizeSortValue(expandedValue, typeInfo)
			if warning != "" {
				detail := diagnostic.WithGoQuotedValue(warning, strings.IndexByte(warning, '"'))
				return "", "", nil, diagnostic.Errorf("where: %v (key=%s, value=%s)", detail, k, expandedValue)
			}
			kv = whereValue{value: sortValue, valueType: string(typeInfo.Name)}
			normalizedByType[cacheKey] = kv
		}
		keyValues[k] = kv
	}
	first := keyValues[keys[0]]
	if len(coalesceKeys) == 0 {
		keyValues = nil
	}
	return first.value, first.valueType, keyValues, nil
}

func metaTypeCacheKey(typeInfo MetaTypeInfo) string {
	return string(typeInfo.Name) + "\x00" + strings.Join(typeInfo.OrderedValues, "\x00")
}

func parseNotExistsWhere(expr string) (string, bool) {
	const suffix = " NOT EXISTS"
	if strings.EqualFold(expr, strings.TrimSpace(suffix)) {
		return "", true
	}
	if len(expr) < len(suffix) || !strings.EqualFold(expr[len(expr)-len(suffix):], suffix) {
		return "", false
	}
	key := strings.TrimSpace(expr[:len(expr)-len(suffix)])
	return key, true
}

func parseWhereKey(key, expr string) (string, []string, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "", nil, diagnostic.Errorf("where: empty key in %q", expr)
	}
	lowerKey := strings.ToLower(key)
	if !strings.HasPrefix(lowerKey, "coalesce(") {
		return key, nil, nil
	}
	if !strings.HasSuffix(key, ")") {
		return "", nil, diagnostic.Errorf("where: unclosed coalesce in %q", expr)
	}
	inner := strings.TrimSpace(key[len("coalesce(") : len(key)-1])
	if inner == "" {
		return "", nil, diagnostic.Errorf("where: empty coalesce key list in %q", expr)
	}
	rawKeys := strings.Split(inner, ",")
	keys := make([]string, 0, len(rawKeys))
	seen := make(map[string]struct{}, len(rawKeys))
	for _, raw := range rawKeys {
		k := strings.TrimSpace(raw)
		if k == "" {
			return "", nil, diagnostic.Errorf("where: empty coalesce key in %q", expr)
		}
		if _, ok := seen[k]; ok {
			return "", nil, diagnostic.Errorf("where: coalesce keys must be unique in %q", expr)
		}
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	if len(keys) < 2 {
		return "", nil, diagnostic.Errorf("where: coalesce requires at least 2 keys in %q", expr)
	}
	return "coalesce(" + strings.Join(keys, ", ") + ")", keys, nil
}
