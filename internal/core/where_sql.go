package core

import (
	"fmt"
	"strings"

	"github.com/ryotapoi/mdhop/internal/indexdb"
)

func (wc *WhereClause) MetaFilterSQL(alias string) (string, []any) {
	if wc == nil || len(wc.Groups) == 0 {
		return "", nil
	}

	var subqueries []string
	var allArgs []any
	for _, group := range wc.Groups {
		sq, args := buildOrGroupSQL(group)
		subqueries = append(subqueries, sq)
		allArgs = append(allArgs, args...)
	}

	if len(subqueries) == 1 {
		return " AND " + indexdb.In(alias, subqueries[0]), allArgs
	}
	for i, sq := range subqueries {
		subqueries[i] = "SELECT * FROM (" + sq + ")"
	}
	return " AND " + indexdb.In(alias, strings.Join(subqueries, " INTERSECT ")), allArgs
}

func buildOrGroupSQL(conds []WhereCond) (string, []any) {
	var unionSQL []string
	var args []any
	for _, c := range conds {
		sql, sqlArgs := buildConditionSQL(c)
		unionSQL = append(unionSQL, sql)
		args = append(args, sqlArgs...)
	}
	return strings.Join(unionSQL, " UNION "), args
}

func buildConditionSQL(c WhereCond) (string, []any) {
	switch c.Op {
	case WhereOpExists:
		return buildExistsSQL(c.Keys)
	case WhereOpNotExists:
		return buildNotExistsSQL(c.Keys)
	case WhereOpNeq:
		return buildNeqSQL(c.Keys)
	default:
		return buildPositiveSQL(c)
	}
}

func buildExistsSQL(keys []whereKey) (string, []any) {
	return "SELECT m.node_id FROM meta m WHERE " + indexdb.In("m.key", indexdb.Placeholders(len(keys))), whereKeyNames(keys)
}

func buildNotExistsSQL(keys []whereKey) (string, []any) {
	return "SELECT n2.id FROM nodes n2 WHERE n2.type = " + indexdb.NoteType + " AND n2.exists_flag = 1 AND NOT EXISTS (SELECT 1 FROM meta m WHERE m.node_id = n2.id AND " +
		indexdb.In("m.key", indexdb.Placeholders(len(keys))) + ")", whereKeyNames(keys)
}

func buildNeqSQL(keys []whereKey) (string, []any) {
	return buildCoalesceSQL(keys, func(key whereKey) (string, []any) {
		return indexdb.NotIn("m.node_id", "SELECT m2.node_id FROM meta m2 WHERE m2.key = ? AND m2.sort_value = ? AND m2.value_type = ?"),
			[]any{key.name, key.storedValue(), key.valueType}
	})
}

var comparisonOpSQL = map[WhereOp]string{
	WhereOpGt:  ">",
	WhereOpLt:  "<",
	WhereOpGte: ">=",
	WhereOpLte: "<=",
}

func buildPositiveSQL(cond WhereCond) (string, []any) {
	return buildCoalesceSQL(cond.Keys, func(key whereKey) (string, []any) {
		switch cond.Op {
		case WhereOpEq:
			return "(m.sort_value = ? AND m.value_type = ?)", []any{key.storedValue(), key.valueType}
		case WhereOpLike:
			return "(m.value LIKE ? ESCAPE '\\')", []any{key.value}
		default:
			return fmt.Sprintf("((m.sort_value %s ? AND m.value_type = ?))", comparisonOpSQL[cond.Op]),
				[]any{key.storedValue(), key.valueType}
		}
	})
}

func buildCoalesceSQL(keys []whereKey, predicate func(key whereKey) (string, []any)) (string, []any) {
	names := whereKeyNames(keys)
	var unionSQL []string
	var args []any
	for i, key := range keys {
		part, partArgs := predicate(key)
		sql := "SELECT m.node_id FROM meta m WHERE m.key = ? AND " + part
		args = append(args, key.name)
		args = append(args, partArgs...)
		if i > 0 {
			sql += " AND NOT EXISTS (SELECT 1 FROM meta mh WHERE mh.node_id = m.node_id AND " + indexdb.In("mh.key", indexdb.Placeholders(i)) + ")"
			args = append(args, names[:i]...)
		}
		unionSQL = append(unionSQL, sql)
	}
	return strings.Join(unionSQL, " UNION "), args
}

func whereKeyNames(keys []whereKey) []any {
	names := make([]any, len(keys))
	for i, key := range keys {
		names[i] = key.name
	}
	return names
}

func (key whereKey) storedValue() string {
	return storedSortValue(key.value, key.valueType)
}
