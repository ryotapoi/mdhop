package core

import (
	"slices"
	"testing"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

func TestQuotedTableLinks(t *testing.T) {
	type occurrence struct {
		line        int
		raw, target string
	}
	const alias = `[[X\|shown]]`
	tests := []struct {
		name, body string
		want       []occurrence
	}{
		{
			name: "quote",
			body: "> | A | B |\n> | --- | --- |\n> | " + alias + " | `[[Hidden]]` |\n" +
				"> | `open | [[Y]] |\n> | close` | [[Z]] |",
			want: []occurrence{{3, alias, "X"}, {4, "[[Y]]", "Y"}, {5, "[[Z]]", "Z"}},
		},
		{
			name: "nested callout with tabs and CRLF",
			body: "> > [!note]\r\n> >\t| A |\r\n>> | --- |\r\n > >\t| " + alias + " |\r\n",
			want: []occurrence{{4, alias, "X"}},
		},
		{
			name: "row with no quote marker",
			body: "> | A |\n> | --- |\n> | " + alias + " |\n| " + alias + " |\n> | " + alias + " |",
			want: []occurrence{{3, alias, "X"}, {4, alias, `X\`}, {5, alias, `X\`}},
		},
		{
			name: "row at a different quote depth",
			body: "> > | A |\n> > | --- |\n> > | " + alias + " |\n> | " + alias + " |\n> > | " + alias + " |",
			want: []occurrence{{3, alias, "X"}, {4, alias, `X\`}, {5, alias, `X\`}},
		},
		{
			name: "header and delimiter at different depths",
			body: "> | A |\n>> | --- |\n>> | " + alias + " |",
			want: []occurrence{{3, alias, `X\`}},
		},
		{
			name: "quote without a table",
			body: "> `[[Hidden]]\nlazy [[AlsoHidden]]\n> close` [[Shown]]",
			want: []occurrence{{3, "[[Shown]]", "Shown"}},
		},
		{
			name: "unquoted table",
			body: "| A |\n| --- |\n| " + alias + " |\n| `[[Y]] |\n| close` |",
			want: []occurrence{{3, alias, "X"}, {4, "[[Y]]", "Y"}},
		},
		{
			name: "fenced quote",
			body: "> | A |\n> | --- |\n> | " + alias + " |\n> ~~~\n> | A |\n> | --- |\n> | [[Hidden]] |\n> ~~~\n> " + alias,
			want: []occurrence{{3, alias, "X"}, {9, alias, `X\`}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []occurrence
			for _, link := range linkparse.ParseStrict(tt.body).Links {
				got = append(got, occurrence{link.LineStart(), link.RawLink(), link.Target()})
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("links = %+v, want %+v", got, tt.want)
			}
			checkBodyLocations(t, tt.body, linkmodel.WikilinkStrict)
		})
	}
}
