package core

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestExpandRelativeDate(t *testing.T) {
	now := time.Date(2026, 6, 11, 9, 30, 0, 0, time.Local)
	tests := []struct {
		token string
		want  string
	}{
		{"today", "2026-06-11"},
		{"today-90d", "2026-03-13"},
		{"today+1y", "2027-06-11"},
		{"today+1d", "2026-06-12"},
		{"today-1w", "2026-06-04"},
		{"today-3m", "2026-03-11"},
		{"today-1y", "2025-06-11"},
		{"today+2w", "2026-06-25"},
		{"2026-03-01", ""},
		{"yesterday", ""},
		{"today-", ""},
		{"today-5", ""},
		{"today-5x", ""},
		{"todayx", ""},
		{"today-90days", ""},
		{"today+999999999999999999999xd", ""},
	}
	for _, tt := range tests {
		got, err := ExpandRelativeDate(tt.token, now)
		if err != nil || got != tt.want {
			t.Errorf("%s: got (%q, %v), want (%q, nil)", tt.token, got, err, tt.want)
		}
	}
}

func TestExpandRelativeDate_RangeAndCalendar(t *testing.T) {
	tests := []struct {
		now   string
		token string
		want  string
	}{
		{"0000-01-01", "today+3652424d", "9999-12-31"},
		{"0000-01-01", "today+3652425d", ""},
		{"9999-12-31", "today-3652424d", "0000-01-01"},
		{"9999-12-31", "today-3652425d", ""},
		{"0000-01-07", "today+521774w", "9999-12-31"},
		{"0000-01-07", "today+521775w", ""},
		{"9999-12-25", "today-521774w", "0000-01-01"},
		{"9999-12-25", "today-521775w", ""},
		{"0000-01-31", "today+119999m", "9999-12-31"},
		{"0000-01-31", "today+120000m", ""},
		{"9999-12-01", "today-119999m", "0000-01-01"},
		{"9999-12-01", "today-120000m", ""},
		{"0000-12-31", "today+9999y", "9999-12-31"},
		{"0000-12-31", "today+10000y", ""},
		{"9999-01-01", "today-9999y", "0000-01-01"},
		{"9999-01-01", "today-10000y", ""},
		{"0000-03-31", "today-1m", "0000-03-02"},
		{"2026-10-31", "today+1m", "2026-12-01"},
		{"2024-02-29", "today+1y", "2025-03-01"},
	}
	for _, tt := range tests {
		const layout = "2006-01-02"
		now, err := time.ParseInLocation(layout, tt.now, time.FixedZone("UTC+14", 14*60*60))
		if err != nil {
			t.Fatal(err)
		}
		got, err := ExpandRelativeDate(tt.token, now)
		var wantErr error
		if tt.want == "" {
			wantErr = ErrRelativeDateOutOfRange
		}
		if got != tt.want || !errors.Is(err, wantErr) {
			t.Errorf("%s at %s: got (%q, %v), want (%q, %v)", tt.token, tt.now, got, err, tt.want, wantErr)
		}
	}
}

func TestExpandRelativeDate_LargeOffsets(t *testing.T) {
	now := time.Date(2026, 6, 11, 9, 30, 0, 0, time.UTC)
	for _, magnitude := range []string{"100000000d", "2635249153387078803w", "9223372036854775807m", "9223372036854775807y", "9223372036854775808y"} {
		for _, sign := range []string{"+", "-"} {
			token := "today" + sign + magnitude
			got, err := ExpandRelativeDate(token, now)
			if got != "" || !errors.Is(err, ErrRelativeDateOutOfRange) {
				t.Errorf("%s: got (%q, %v), want an out-of-range error", token, got, err)
			}
		}
	}
}

func TestParseWhere_RelativeDate(t *testing.T) {
	// updated is not declared as date; a relative date still forces the date
	// type, and = expands the token like range comparisons do.
	for _, tt := range []struct {
		expr string
		op   WhereOp
	}{
		{"updated<today-90d", WhereOpLt},
		{"updated=today", WhereOpEq},
	} {
		t.Run(tt.expr, func(t *testing.T) {
			wc, err := ParseWhere([]string{tt.expr}, MetaConfig{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			c := wc.Conditions[0]
			if c.Key != "updated" || c.Op != tt.op {
				t.Fatalf("got {%q, %d}, want {updated, %d}", c.Key, c.Op, tt.op)
			}
			if c.valueType != string(MetaTypeDate) {
				t.Errorf("valueType = %q, want %q", c.valueType, MetaTypeDate)
			}
			// Value must be a normalized date string (YYYY-MM-DD), not the raw token.
			if _, err := time.Parse("2006-01-02", c.Value); err != nil {
				t.Errorf("value = %q is not a normalized date: %v", c.Value, err)
			}
		})
	}
}

func TestParseWhere_RelativeDateOutOfRange(t *testing.T) {
	metaCfg := MetaConfig{Types: map[string]MetaTypeInfo{
		"reviewed": {Name: MetaTypeDate},
		"title":    {Name: MetaTypeString},
		"status":   {Name: MetaTypeString},
	}}
	for _, token := range []string{"today+9223372036854775807y", "today+2635249153387078803w", "today+100000000d", "today+9223372036854775808y"} {
		for _, key := range []string{"reviewed", "updated", "coalesce(title, reviewed)", "coalesce(updated, status)"} {
			expr := key + "=" + token
			if _, err := ParseWhere([]string{expr}, metaCfg); !errors.Is(err, ErrRelativeDateOutOfRange) {
				t.Errorf("%s: got %v, want an out-of-range error", expr, err)
			}
		}
	}
	const literal = "today+9223372036854775808y"
	for _, expr := range []string{"title=" + literal, "coalesce(title, status)=" + literal, "reviewed~" + literal} {
		wc, err := ParseWhere([]string{expr}, metaCfg)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		if got := wc.Conditions[0].Value; got != literal {
			t.Errorf("%s: got %q, want %q", expr, got, literal)
		}
	}
}

func TestParseWhere_SingleCondition(t *testing.T) {
	tests := []struct {
		expr         string
		key          string
		op           WhereOp
		value        string
		coalesceKeys string
	}{
		{"priority=1", "priority", WhereOpEq, "1", ""},
		// Undeclared keys fall back to string comparison.
		{"unknown>abc", "unknown", WhereOpGt, "abc", ""},
		{"priority", "priority", WhereOpExists, "", ""},
		{"priority NOT EXISTS", "priority", WhereOpNotExists, "", ""},
		{"coalesce(reviewed, updated)", "coalesce(reviewed, updated)", WhereOpExists, "", "reviewed,updated"},
		{"coalesce(reviewed, updated) NOT EXISTS", "coalesce(reviewed, updated)", WhereOpNotExists, "", "reviewed,updated"},
		// The leftmost operator splits the expression.
		{"url~https://example.test/?q=x", "url", WhereOpLike, "https://example.test/?q=x", ""},
		{"title=a!=b", "title", WhereOpEq, "a!=b", ""},
		{"title>a=b", "title", WhereOpGt, "a=b", ""},
		{"title<a=b", "title", WhereOpLt, "a=b", ""},
		{"title>=a!=b", "title", WhereOpGte, "a!=b", ""},
		{"title<=a!=b", "title", WhereOpLte, "a!=b", ""},
		{"title!=a=b", "title", WhereOpNeq, "a=b", ""},
		// A NOT EXISTS suffix in a comparison value is part of the value.
		{"title=SQL NOT EXISTS", "title", WhereOpEq, "SQL NOT EXISTS", ""},
		{"title!=SQL NOT EXISTS", "title", WhereOpNeq, "SQL NOT EXISTS", ""},
		{"title~% NOT EXISTS", "title", WhereOpLike, "% NOT EXISTS", ""},
		{"title>SQL NOT EXISTS", "title", WhereOpGt, "SQL NOT EXISTS", ""},
		{"title<SQL NOT EXISTS", "title", WhereOpLt, "SQL NOT EXISTS", ""},
		{"title>=SQL NOT EXISTS", "title", WhereOpGte, "SQL NOT EXISTS", ""},
		{"title<=SQL NOT EXISTS", "title", WhereOpLte, "SQL NOT EXISTS", ""},
		// Whitespace on the right-hand side of ~ is part of the match pattern.
		{"title~ act%", "title", WhereOpLike, " act%", ""},
		{"title~% ", "title", WhereOpLike, "% ", ""},
		{" title ~ % ", "title", WhereOpLike, " % ", ""},
		{"title~ ", "title", WhereOpLike, " ", ""},
		// Other operators trim surrounding whitespace.
		{" title = active ", "title", WhereOpEq, "active", ""},
		{" title ", "title", WhereOpExists, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			wc, err := ParseWhere([]string{tt.expr}, MetaConfig{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(wc.Conditions) != 1 {
				t.Fatalf("conditions = %d, want 1", len(wc.Conditions))
			}
			c := wc.Conditions[0]
			if c.Key != tt.key || c.Op != tt.op || c.Value != tt.value {
				t.Errorf("got {%q, %d, %q}, want {%q, %d, %q}", c.Key, c.Op, c.Value, tt.key, tt.op, tt.value)
			}
			if got := strings.Join(c.CoalesceKeys, ","); got != tt.coalesceKeys {
				t.Errorf("CoalesceKeys = %q, want %q", got, tt.coalesceKeys)
			}
		})
	}
}

func TestParseWhere_Like_JoinedPreservesWhitespace(t *testing.T) {
	for _, separator := range []string{" && ", " || "} {
		t.Run(separator, func(t *testing.T) {
			wc, err := ParseWhere([]string{"title~ % " + separator + "title~% "}, MetaConfig{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			conds := wc.Conditions
			if separator == " || " {
				conds = wc.OrGroups[0]
			}
			for i, want := range []string{" % ", "% "} {
				if conds[i].Value != want {
					t.Errorf("condition %d value = %q, want %q", i, conds[i].Value, want)
				}
			}
		})
	}
}

func TestParseWhere_Comparisons(t *testing.T) {
	metaCfg := MetaConfig{
		Types: map[string]MetaTypeInfo{
			"priority": {Name: MetaTypeNumber},
		},
	}
	tests := []struct {
		expr   string
		wantOp WhereOp
		wantV  string
	}{
		{"priority>1", WhereOpGt, "100000000000000000001.00000000"},
		{"priority<3", WhereOpLt, "100000000000000000003.00000000"},
		{"priority>=5", WhereOpGte, "100000000000000000005.00000000"},
		{"priority<=10", WhereOpLte, "100000000000000000010.00000000"},
	}
	for _, tt := range tests {
		wc, err := ParseWhere([]string{tt.expr}, metaCfg)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", tt.expr, err)
		}
		c := wc.Conditions[0]
		if c.Op != tt.wantOp {
			t.Errorf("%s: op = %d, want %d", tt.expr, c.Op, tt.wantOp)
		}
		if c.Value != tt.wantV {
			t.Errorf("%s: value = %q, want %q", tt.expr, c.Value, tt.wantV)
		}
	}
}

func TestParseWhere_CoalesceComparison(t *testing.T) {
	metaCfg := MetaConfig{
		Types: map[string]MetaTypeInfo{
			"reviewed": {Name: MetaTypeDate},
			"updated":  {Name: MetaTypeString},
		},
	}
	wc, err := ParseWhere([]string{"coalesce(reviewed, updated) <= 2025-07-04"}, metaCfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	c := wc.Conditions[0]
	if c.Key != "coalesce(reviewed, updated)" || c.Op != WhereOpLte || c.Value != "2025-07-04" {
		t.Errorf("got {%q, %d, %q}, want {coalesce(reviewed, updated), Lte, 2025-07-04}", c.Key, c.Op, c.Value)
	}
	if got, want := strings.Join(c.CoalesceKeys, ","), "reviewed,updated"; got != want {
		t.Errorf("CoalesceKeys = %q, want %q", got, want)
	}
	if c.valueType != string(MetaTypeDate) {
		t.Errorf("valueType = %q, want date", c.valueType)
	}
	if got := c.keyValues["reviewed"]; got != (whereValue{value: "2025-07-04", valueType: "date"}) {
		t.Errorf("reviewed keyValue = %+v, want date-normalized date", got)
	}
	if got := c.keyValues["updated"]; got != (whereValue{value: "2025-07-04", valueType: "string"}) {
		t.Errorf("updated keyValue = %+v, want string-normalized date", got)
	}
}

func TestParseWhere_Errors(t *testing.T) {
	metaCfg := MetaConfig{
		Types: map[string]MetaTypeInfo{
			"priority": {Name: MetaTypeNumber},
			"created":  {Name: MetaTypeDate},
		},
	}
	for _, tt := range []struct {
		expr    string
		message string
	}{
		{"=value", "empty key"},
		{"key=", "empty value"},
		{" NOT EXISTS", ""},
		{"priority>abc", ""},
		{"status=active && ", "empty condition"},
		{" && status=active", "empty condition"},
		{" && ", ""},
		{"status=active || ", "empty condition"},
		{" || status=active", "empty condition"},
		{"status=active || priority>1 && created<today", "cannot mix && and ||"},
		// "&&" without surrounding spaces is not a separator, so the date
		// value "X&&created<=Y" fails normalization.
		{"created>=X&&created<=Y", ""},
		{"coalesce()<=2025-07-04", ""},
		{"coalesce(reviewed)<=2025-07-04", ""},
		{"coalesce(reviewed, )<=2025-07-04", ""},
		{"coalesce(reviewed, updated<=2025-07-04", ""},
		{"coalesce(reviewed, reviewed)<=2025-07-04", ""},
		{"coalesce(reviewed,  reviewed)<=2025-07-04", ""},
	} {
		t.Run(tt.expr, func(t *testing.T) {
			_, err := ParseWhere([]string{tt.expr}, metaCfg)
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.HasPrefix(err.Error(), "where:") || !strings.Contains(err.Error(), tt.message) {
				t.Errorf("error = %v, want where-prefixed error containing %q", err, tt.message)
			}
		})
	}
}

func TestParseWhere_Empty(t *testing.T) {
	wc, err := ParseWhere(nil, MetaConfig{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if wc != nil {
		t.Errorf("expected nil, got %v", wc)
	}
}

// --- ParseWhere || tests ---

func TestParseWhere_Or_TwoConds(t *testing.T) {
	wc, err := ParseWhere([]string{"status=active || priority>1"}, MetaConfig{
		Types: map[string]MetaTypeInfo{
			"priority": {Name: MetaTypeNumber},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(wc.Conditions) != 0 {
		t.Errorf("Conditions = %d, want 0", len(wc.Conditions))
	}
	if len(wc.OrGroups) != 1 {
		t.Fatalf("OrGroups = %d, want 1", len(wc.OrGroups))
	}
	g := wc.OrGroups[0]
	if len(g) != 2 {
		t.Fatalf("group len = %d, want 2", len(g))
	}
	if g[0].Key != "status" || g[0].Op != WhereOpEq || g[0].Value != "active" {
		t.Errorf("g[0] = {%q, %d, %q}, want {status, Eq, active}", g[0].Key, g[0].Op, g[0].Value)
	}
	if g[1].Key != "priority" || g[1].Op != WhereOpGt {
		t.Errorf("g[1] = {%q, %d}, want {priority, Gt}", g[1].Key, g[1].Op)
	}
}

func TestParseWhere_Or_Coalesce(t *testing.T) {
	wc, err := ParseWhere([]string{"coalesce(reviewed, updated)<=2025-07-04 || status=done"}, MetaConfig{
		Types: map[string]MetaTypeInfo{
			"reviewed": {Name: MetaTypeDate},
			"updated":  {Name: MetaTypeDate},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(wc.OrGroups) != 1 {
		t.Fatalf("OrGroups = %d, want 1", len(wc.OrGroups))
	}
	c := wc.OrGroups[0][0]
	if c.Key != "coalesce(reviewed, updated)" || c.Op != WhereOpLte {
		t.Errorf("coalesce condition = {%q, %d}, want {coalesce(reviewed, updated), Lte}", c.Key, c.Op)
	}
	if got, want := strings.Join(c.CoalesceKeys, ","), "reviewed,updated"; got != want {
		t.Errorf("CoalesceKeys = %q, want %q", got, want)
	}
}

func TestParseWhere_Or_NoSpaceNotSplit(t *testing.T) {
	wc, err := ParseWhere([]string{"status=active||status=done"}, MetaConfig{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(wc.Conditions) != 1 {
		t.Fatalf("Conditions = %d, want 1", len(wc.Conditions))
	}
	if wc.Conditions[0].Value != "active||status=done" {
		t.Errorf("value = %q, want literal unsplit value", wc.Conditions[0].Value)
	}
}

// --- MetaFilterSQL tests ---

func TestWhereClause_Nil(t *testing.T) {
	var wc *WhereClause
	sql, args := wc.MetaFilterSQL("n.id")
	if sql != "" || args != nil {
		t.Errorf("nil: sql=%q args=%v, want empty", sql, args)
	}

	sql, args = (&WhereClause{}).MetaFilterSQL("n.id")
	if sql != "" || args != nil {
		t.Errorf("empty: sql=%q args=%v, want empty", sql, args)
	}
}

func TestWhereClause_NotExists(t *testing.T) {
	wc := &WhereClause{Conditions: []WhereCond{
		{Key: "priority", Op: WhereOpNotExists},
	}}
	sql, args := wc.MetaFilterSQL("n.id")
	if !strings.Contains(sql, "NOT EXISTS") {
		t.Errorf("NOT EXISTS should use anti-exists subquery: %q", sql)
	}
	if !strings.Contains(sql, "n2.type = 'note'") || !strings.Contains(sql, "n2.exists_flag = 1") {
		t.Errorf("NOT EXISTS should only return existing notes: %q", sql)
	}
	if len(args) != 1 {
		t.Errorf("args = %v, want 1 element", args)
	}
	if args[0] != "priority" {
		t.Errorf("args = %v, want [priority]", args)
	}
}

func TestWhereClause_CoalesceComparisonPerKeyTypes(t *testing.T) {
	metaCfg := MetaConfig{
		Types: map[string]MetaTypeInfo{
			"reviewed": {Name: MetaTypeDate},
			"updated":  {Name: MetaTypeString},
		},
	}
	wc, err := ParseWhere([]string{"coalesce(reviewed, updated)<=2025-7-4"}, metaCfg)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	sql, args := wc.MetaFilterSQL("n.id")
	if !strings.Contains(sql, "m.value_type = ?") {
		t.Fatalf("coalesce comparison should use type guards: %q", sql)
	}
	wantArgs := []any{"reviewed", "b:2025-07-04", "date", "updated", "b:2025-7-4", "string", "reviewed"}
	if len(args) != len(wantArgs) {
		t.Fatalf("args = %v, want %v", args, wantArgs)
	}
	for i := range wantArgs {
		if args[i] != wantArgs[i] {
			t.Fatalf("args = %v, want %v", args, wantArgs)
		}
	}
}

// --- Integration tests (vault_query_where) ---

func setupWhereVault(t *testing.T) string {
	t.Helper()
	vault := copyVaultForQuery(t, "vault_query_where")
	buildForQuery(t, vault)
	return vault
}

func loadMetaCfg(t *testing.T, vault string) MetaConfig {
	t.Helper()
	cfg, err := LoadConfig(vault)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	return cfg.Meta
}

// queryBacklinksWhere returns the sorted names of A.md's backlinks that match exprs.
func queryBacklinksWhere(t *testing.T, vault string, exprs ...string) []string {
	t.Helper()
	wc, err := ParseWhere(exprs, loadMetaCfg(t, vault))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	res, err := Query(vault, EntrySpec{File: "A.md"}, QueryOptions{
		Relations: []string{"backlinks"},
		Where:     wc,
	})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	return sortedQueryNames(res.Backlinks)
}

func sortedQueryNames(nodes []QueryNode) []string {
	names := []string{}
	for _, n := range nodes {
		names = append(names, n.Name)
	}
	sort.Strings(names)
	return names
}

// Fixture backlinks of A.md:
//
//	B: priority=2 status=active reviewed=2024-01-01 updated=2026-01-01 aliases=[beta,bravo]
//	C: priority=3 status=done   reviewed=2026-01-01 updated=2024-01-01 aliases=[charlie]
//	D: no frontmatter
//	E: priority=abc (stored as string) status=active updated=2024-01-01
func TestQueryBacklinksWhere(t *testing.T) {
	vault := setupWhereVault(t)
	for _, tt := range []struct {
		name  string
		exprs []string
		want  []string
	}{
		{"nil where", nil, []string{"B", "C", "D", "E"}},
		{"eq", []string{"status=active"}, []string{"B", "E"}},
		// E's string-typed priority is excluded by the number type guard.
		{"gt type guard", []string{"priority>1"}, []string{"B", "C"}},
		{"exists", []string{"priority"}, []string{"B", "C", "E"}},
		{"not exists", []string{"priority NOT EXISTS"}, []string{"D"}},
		// != requires the key to exist with a different value.
		{"neq", []string{"status!=done"}, []string{"B", "E"}},
		{"neq list value", []string{"aliases!=beta"}, []string{"C"}},
		{"like", []string{"status~act%"}, []string{"B", "E"}},
		{"separate flags same key", []string{"priority=2", "priority=3"}, []string{}},
		{"separate flags different keys", []string{"status=active", "priority>1"}, []string{"B"}},
		{"and expression", []string{"priority>=2 && priority<=3"}, []string{"B", "C"}},
		{"and expression as separate flags", []string{"priority>=2", "priority<=3"}, []string{"B", "C"}},
		{"and mixed keys", []string{"status!=done && priority>1"}, []string{"B"}},
		{"and neq same key", []string{"status!=done && status!=active"}, []string{}},
		{"or same key", []string{"priority=2 || priority=3"}, []string{"B", "C"}},
		{"or different keys", []string{"status=done || priority=2"}, []string{"B", "C"}},
		{"or expression and separate flag", []string{"status=active || status=done", "priority=2"}, []string{"B"}},
		// B matches by reviewed and E falls back to updated. C would match by
		// updated under a naive OR, but its reviewed value exists and is too recent.
		{"coalesce priority", []string{"coalesce(reviewed, updated)<=2025-07-04"}, []string{"B", "E"}},
		{"coalesce exists", []string{"coalesce(reviewed, updated)"}, []string{"B", "C", "E"}},
		{"or coalesce", []string{"coalesce(reviewed, updated)<=2025-07-04 || status=done"}, []string{"B", "C", "E"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := queryBacklinksWhere(t, vault, tt.exprs...); !slices.Equal(got, tt.want) {
				t.Errorf("%v: got %v, want %v", tt.exprs, got, tt.want)
			}
		})
	}
}

func TestQueryOutgoingWhere(t *testing.T) {
	vault := setupWhereVault(t)
	metaCfg := loadMetaCfg(t, vault)
	wc, err := ParseWhere([]string{"status=active"}, metaCfg)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	// B links to A. A has status=active.
	res, err := Query(vault, EntrySpec{File: "B.md"}, QueryOptions{
		Relations: []string{"outgoing"},
		Where:     wc,
	})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if got := sortedQueryNames(res.Outgoing); !slices.Equal(got, []string{"A"}) {
		t.Errorf("outgoing status=active = %v, want [A]", got)
	}
}

func TestQueryTwoHopWhere(t *testing.T) {
	vault := setupWhereVault(t)
	wc, err := ParseWhere([]string{"status=active"}, loadMetaCfg(t, vault))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Query(vault, EntrySpec{File: "B.md"}, QueryOptions{Relations: []string{FieldQueryTwoHop}, Where: wc})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.TwoHop) != 1 || res.TwoHop[0].Name != "E" {
		t.Fatalf("filtered twohop = %+v, want E", res.TwoHop)
	}
	if len(res.TwoHop[0].Relation) != 1 || res.TwoHop[0].Relation[0].Name != "A" {
		t.Fatalf("relations = %+v, want A", res.TwoHop[0].Relation)
	}
}

func TestQueryBacklinksWhere_CoalesceDifferingTypesFallback(t *testing.T) {
	vault := copyVaultForQuery(t, "vault_query_where")
	cfg := []byte("[meta]\n[meta.types]\ncreated = 'date'\npriority = 'number'\nreviewed = 'date'\nstatus = 'string'\n")
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), cfg, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	buildForQuery(t, vault)
	if _, ok := loadMetaCfg(t, vault).Types["updated"]; ok {
		t.Fatal("updated must be undeclared for this regression test")
	}
	// E has only updated. With updated undeclared, it is stored as value_type=string
	// and must still be compared by the updated branch's own string type.
	if got := queryBacklinksWhere(t, vault, "coalesce(reviewed, updated)<=2025-07-04"); !slices.Equal(got, []string{"B", "E"}) {
		t.Errorf("coalesce reviewed date, updated string = %v, want [B E]", got)
	}
}

func TestQueryBacklinksWhere_CoalesceEqAndNeqParenthesized(t *testing.T) {
	vault := copyVaultForQuery(t, "vault_query_where")
	note := "---\npriority: 9\nstatus: active\ncreated: 2025-04-01\nupdated: 2025-01-01\n---\n\n# F\n\nLinks to A:\n- [[A]]\n"
	if err := os.WriteFile(filepath.Join(vault, "F.md"), []byte(note), 0o644); err != nil {
		t.Fatalf("write note: %v", err)
	}
	buildForQuery(t, vault)
	got := queryBacklinksWhere(t, vault,
		"coalesce(reviewed, updated)=2024-01-01",
		"coalesce(reviewed, updated)!=2026-01-01",
	)
	if !slices.Equal(got, []string{"B", "E"}) {
		t.Errorf("coalesce eq intersect neq = %v, want [B E]", got)
	}
}
