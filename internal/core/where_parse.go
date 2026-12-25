package core

import (
	"strings"
	"time"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
)

type WhereOp int

const (
	WhereOpEq WhereOp = iota
	WhereOpNeq
	WhereOpLike
	WhereOpGt
	WhereOpLt
	WhereOpGte
	WhereOpLte
	WhereOpExists
	WhereOpNotExists
)

type WhereCond struct {
	Op   WhereOp
	Keys []whereKey
}

type whereKey struct {
	name      string
	value     string
	valueType string
}

type WhereClause struct {
	Groups [][]WhereCond
}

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

func ParseWhere(exprs []string, metaCfg MetaConfig) (*WhereClause, error) {
	if len(exprs) == 0 {
		return nil, nil
	}

	var groups [][]WhereCond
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
			for _, c := range group {
				groups = append(groups, []WhereCond{c})
			}
		case hasOr:
			group, err := parseWhereGroup(expr, "||", metaCfg)
			if err != nil {
				return nil, err
			}
			groups = append(groups, group)
		default:
			c, err := parseOneWhere(expr, metaCfg)
			if err != nil {
				return nil, err
			}
			groups = append(groups, []WhereCond{c})
		}
	}
	return &WhereClause{Groups: groups}, nil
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

	operatorIndex, idx := -1, -1
	for i, ot := range operatorTable {
		pos := strings.Index(expr, ot.str)
		if pos >= 0 && (idx < 0 || pos < idx) {
			operatorIndex, idx = i, pos
		}
	}
	if operatorIndex >= 0 {
		ot := operatorTable[operatorIndex]
		rawValue := expr[idx+len(ot.str):]

		names, err := parseWhereKeys(expr[:idx], trimmedExpr)
		if err != nil {
			return WhereCond{}, err
		}
		if rawValue == "" {
			return WhereCond{}, diagnostic.Errorf("where: empty value in %q", trimmedExpr)
		}

		if ot.op == WhereOpLike {
			return WhereCond{Op: ot.op, Keys: whereKeys(names, rawValue)}, nil
		}

		value := strings.TrimSpace(rawValue)
		if value == "" {
			return WhereCond{}, diagnostic.Errorf("where: empty value in %q", trimmedExpr)
		}

		keys, err := normalizeWhereValue(names, value, metaCfg)
		if err != nil {
			return WhereCond{}, err
		}
		return WhereCond{Op: ot.op, Keys: keys}, nil
	}

	op, keyExpr := WhereOpExists, trimmedExpr
	if key, ok := parseNotExistsWhere(trimmedExpr); ok {
		op, keyExpr = WhereOpNotExists, key
	}
	names, err := parseWhereKeys(keyExpr, trimmedExpr)
	if err != nil {
		return WhereCond{}, err
	}
	return WhereCond{Op: op, Keys: whereKeys(names, "")}, nil
}

func whereKeys(names []string, value string) []whereKey {
	keys := make([]whereKey, len(names))
	for i, name := range names {
		keys[i] = whereKey{name: name, value: value}
	}
	return keys
}

func normalizeWhereValue(names []string, value string, metaCfg MetaConfig) ([]whereKey, error) {
	relativeDate, relativeDateErr := ExpandRelativeDate(value, time.Now())

	keys := make([]whereKey, 0, len(names))
	for _, name := range names {
		typeInfo, declared := metaCfg.LookupType(name)
		comparisonValue := value
		if !declared || typeInfo.Name != MetaTypeString {
			if relativeDateErr != nil {
				return nil, diagnostic.Errorf("where: %w (key=%s, value=%s)", relativeDateErr, name, value)
			}
			if relativeDate != "" {
				comparisonValue = relativeDate
				typeInfo = MetaTypeInfo{Name: MetaTypeDate}
			}
		}
		sortValue, warning := NormalizeSortValue(comparisonValue, typeInfo)
		if warning != "" {
			detail := diagnostic.WithGoQuotedValue(warning, strings.IndexByte(warning, '"'))
			return nil, diagnostic.Errorf("where: %v (key=%s, value=%s)", detail, name, comparisonValue)
		}
		keys = append(keys, whereKey{name: name, value: sortValue, valueType: string(typeInfo.Name)})
	}
	return keys, nil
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

func parseWhereKeys(key, expr string) ([]string, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, diagnostic.Errorf("where: empty key in %q", expr)
	}
	lowerKey := strings.ToLower(key)
	if !strings.HasPrefix(lowerKey, "coalesce(") {
		return []string{key}, nil
	}
	if !strings.HasSuffix(key, ")") {
		return nil, diagnostic.Errorf("where: unclosed coalesce in %q", expr)
	}
	inner := strings.TrimSpace(key[len("coalesce(") : len(key)-1])
	if inner == "" {
		return nil, diagnostic.Errorf("where: empty coalesce key list in %q", expr)
	}
	rawKeys := strings.Split(inner, ",")
	keys := make([]string, 0, len(rawKeys))
	seen := make(map[string]struct{}, len(rawKeys))
	for _, raw := range rawKeys {
		k := strings.TrimSpace(raw)
		if k == "" {
			return nil, diagnostic.Errorf("where: empty coalesce key in %q", expr)
		}
		if _, ok := seen[k]; ok {
			return nil, diagnostic.Errorf("where: coalesce keys must be unique in %q", expr)
		}
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	if len(keys) < 2 {
		return nil, diagnostic.Errorf("where: coalesce requires at least 2 keys in %q", expr)
	}
	return keys, nil
}
