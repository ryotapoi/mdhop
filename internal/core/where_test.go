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
		for _, key := range wc.Groups[0][0].Keys {
			if key.value != literal {
				t.Errorf("%s: %s = %q, want %q", expr, key.name, key.value, literal)
			}
		}
	}
}

func TestParseWhere_SingleCondition(t *testing.T) {
	tests := []struct {
		expr  string
		keys  string
		op    WhereOp
		value string
	}{
		{"priority=1", "priority", WhereOpEq, "1"},
		{"unknown>abc", "unknown", WhereOpGt, "abc"},
		{"priority", "priority", WhereOpExists, ""},
		{"priority NOT EXISTS", "priority", WhereOpNotExists, ""},
		{"coalesce(reviewed, updated)", "reviewed,updated", WhereOpExists, ""},
		{"coalesce(reviewed, updated) NOT EXISTS", "reviewed,updated", WhereOpNotExists, ""},
		{"url~https://example.test/?q=x", "url", WhereOpLike, "https://example.test/?q=x"},
		{"title=a!=b", "title", WhereOpEq, "a!=b"},
		{"title>a=b", "title", WhereOpGt, "a=b"},
		{"title<a=b", "title", WhereOpLt, "a=b"},
		{"title>=a!=b", "title", WhereOpGte, "a!=b"},
		{"title<=a!=b", "title", WhereOpLte, "a!=b"},
		{"title!=a=b", "title", WhereOpNeq, "a=b"},
		{"title=SQL NOT EXISTS", "title", WhereOpEq, "SQL NOT EXISTS"},
		{"title~% NOT EXISTS", "title", WhereOpLike, "% NOT EXISTS"},
		{"title~ act%", "title", WhereOpLike, " act%"},
		{"title~% ", "title", WhereOpLike, "% "},
		{" title ~ % ", "title", WhereOpLike, " % "},
		{"title~ ", "title", WhereOpLike, " "},
		{" title = active ", "title", WhereOpEq, "active"},
		{" title ", "title", WhereOpExists, ""},
	}
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			wc, err := ParseWhere([]string{tt.expr}, MetaConfig{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(wc.Groups) != 1 || len(wc.Groups[0]) != 1 {
				t.Fatalf("groups = %+v, want one condition", wc.Groups)
			}
			c := wc.Groups[0][0]
			var names []string
			for _, key := range c.Keys {
				names = append(names, key.name)
				if key.value != tt.value {
					t.Errorf("%s value = %q, want %q", key.name, key.value, tt.value)
				}
			}
			if got := strings.Join(names, ","); got != tt.keys || c.Op != tt.op {
				t.Errorf("got {%q, %d}, want {%q, %d}", got, c.Op, tt.keys, tt.op)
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
			wantGroups := 2
			if separator == " || " {
				wantGroups = 1
			}
			if len(wc.Groups) != wantGroups {
				t.Fatalf("groups = %+v, want %d", wc.Groups, wantGroups)
			}
			conds := slices.Concat(wc.Groups...)
			for i, want := range []string{" % ", "% "} {
				if got := conds[i].Keys[0].value; got != want {
					t.Errorf("condition %d value = %q, want %q", i, got, want)
				}
			}
		})
	}
}

func TestParseWhere_CoalesceComparison(t *testing.T) {
	metaCfg := MetaConfig{
		Types: map[string]MetaTypeInfo{
			"reviewed": {Name: MetaTypeDate},
			"updated":  {Name: MetaTypeString},
		},
	}
	wc, err := ParseWhere([]string{"coalesce(reviewed, updated) <= 2025-7-4"}, metaCfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	c := wc.Groups[0][0]
	want := []whereKey{
		{name: "reviewed", value: "2025-07-04", valueType: "date"},
		{name: "updated", value: "2025-7-4", valueType: "string"},
	}
	if c.Op != WhereOpLte || !slices.Equal(c.Keys, want) {
		t.Errorf("got {%d, %+v}, want {Lte, %+v}", c.Op, c.Keys, want)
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

func TestParseWhere_Or_NoSpaceNotSplit(t *testing.T) {
	wc, err := ParseWhere([]string{"status=active||status=done"}, MetaConfig{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(wc.Groups) != 1 || len(wc.Groups[0]) != 1 {
		t.Fatalf("groups = %+v, want one condition", wc.Groups)
	}
	if got := wc.Groups[0][0].Keys[0].value; got != "active||status=done" {
		t.Errorf("value = %q, want literal unsplit value", got)
	}
}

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

func queryBacklinksWhere(t *testing.T, vault string, exprs ...string) []string {
	t.Helper()
	wc, err := ParseWhere(exprs, searchVaultConfig(t, vault))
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
	return sortedQueryNames(res.Backlinks.Value())
}

func sortedQueryNames(nodes []QueryNode) []string {
	names := []string{}
	for _, n := range nodes {
		names = append(names, n.Name)
	}
	sort.Strings(names)
	return names
}

func TestQueryBacklinksWhere(t *testing.T) {
	vault := copyBuiltVault(t, "vault_query_where")
	for _, tt := range []struct {
		name  string
		exprs []string
		want  []string
	}{
		{"nil where", nil, []string{"B", "C", "D", "E"}},
		{"eq", []string{"status=active"}, []string{"B", "E"}},
		{"gt type guard", []string{"priority>1"}, []string{"B", "C"}},
		{"exists", []string{"priority"}, []string{"B", "C", "E"}},
		{"not exists", []string{"priority NOT EXISTS"}, []string{"D"}},
		{"neq", []string{"status!=done"}, []string{"B", "E"}},
		{"neq list value", []string{"aliases!=beta"}, []string{"C"}},
		{"like", []string{"status~act%"}, []string{"B", "E"}},
		{"separate flags same key", []string{"priority=2", "priority=3"}, []string{}},
		{"separate flags different keys", []string{"status=active", "priority>1"}, []string{"B"}},
		{"and expression", []string{"priority>=2 && priority<=3"}, []string{"B", "C"}},
		{"and mixed keys", []string{"status!=done && priority>1"}, []string{"B"}},
		{"or different keys", []string{"status=done || priority=2"}, []string{"B", "C"}},
		{"or expression and separate flag", []string{"status=active || status=done", "priority=2"}, []string{"B"}},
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
	vault := copyBuiltVault(t, "vault_query_where")
	metaCfg := searchVaultConfig(t, vault)
	wc, err := ParseWhere([]string{"status=active"}, metaCfg)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	res, err := Query(vault, EntrySpec{File: "B.md"}, QueryOptions{
		Relations: []string{"outgoing"},
		Where:     wc,
	})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if got := sortedQueryNames(res.Outgoing.Value()); !slices.Equal(got, []string{"A"}) {
		t.Errorf("outgoing status=active = %v, want [A]", got)
	}
}

func TestQueryTwoHopWhere(t *testing.T) {
	vault := copyBuiltVault(t, "vault_query_where")
	wc, err := ParseWhere([]string{"status=active"}, searchVaultConfig(t, vault))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Query(vault, EntrySpec{File: "B.md"}, QueryOptions{Relations: []string{FieldQueryTwoHop}, Where: wc})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.TwoHop.Value()) != 1 || res.TwoHop.Value()[0].Name != "E" {
		t.Fatalf("filtered twohop = %+v, want E", res.TwoHop.Value())
	}
	if len(res.TwoHop.Value()[0].Relation) != 1 || res.TwoHop.Value()[0].Relation[0].Name != "A" {
		t.Fatalf("relations = %+v, want A", res.TwoHop.Value()[0].Relation)
	}
}

func TestQueryBacklinksWhere_CoalesceDifferingTypesFallback(t *testing.T) {
	vault := copyVault(t, "vault_query_where")
	cfg := []byte("[meta]\n[meta.types]\ncreated = 'date'\npriority = 'number'\nreviewed = 'date'\nstatus = 'string'\n")
	if err := os.WriteFile(filepath.Join(vault, "mdhop.toml"), cfg, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	buildVault(t, vault)
	if _, ok := searchVaultConfig(t, vault).Types["updated"]; ok {
		t.Fatal("updated must be undeclared for this regression test")
	}
	if got := queryBacklinksWhere(t, vault, "coalesce(reviewed, updated)<=2025-07-04"); !slices.Equal(got, []string{"B", "E"}) {
		t.Errorf("coalesce reviewed date, updated string = %v, want [B E]", got)
	}
}

func TestQueryBacklinksWhere_CoalesceEqAndNeqParenthesized(t *testing.T) {
	vault := copyVault(t, "vault_query_where")
	note := "---\npriority: 9\nstatus: active\ncreated: 2025-04-01\nupdated: 2025-01-01\n---\n\n# F\n\nLinks to A:\n- [[A]]\n"
	if err := os.WriteFile(filepath.Join(vault, "F.md"), []byte(note), 0o644); err != nil {
		t.Fatalf("write note: %v", err)
	}
	buildVault(t, vault)
	got := queryBacklinksWhere(t, vault,
		"coalesce(reviewed, updated)=2024-01-01",
		"coalesce(reviewed, updated)!=2026-01-01",
	)
	if !slices.Equal(got, []string{"B", "E"}) {
		t.Errorf("coalesce eq intersect neq = %v, want [B E]", got)
	}
}
