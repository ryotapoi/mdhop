package main

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

func FuzzTerminalText(f *testing.F) {
	for _, seed := range []string{"", "日本語\u2028\u2029", "\x00\t\n\x1b\x7f\u0085\u009f", `\x1b\u001b\n\\" `, "\xff\xfe\xef\xbf\xbd"} {
		f.Add(seed)
	}
	testutil.FuzzText(f, func(t *testing.T, input string) {
		escaped, quoted, jsonQuoted := escapeText(input), quoteText(input), quoteJSONText(input)
		for _, text := range []terminalText{escaped, quoted, jsonQuoted} {
			if !utf8.ValidString(string(text)) || strings.ContainsFunc(string(text), unicode.IsControl) {
				t.Fatalf("unsafe terminal output %q for %q", text, input)
			}
		}
		for _, literal := range []string{
			`"` + strings.ReplaceAll(string(escaped), `"`, `\"`) + `"`,
			string(quoted),
		} {
			if got, err := strconv.Unquote(literal); err != nil || got != input {
				t.Errorf("unquote %q = %q, %v, want %q", literal, got, err, input)
			}
		}
		var got string
		if err := json.Unmarshal([]byte(jsonQuoted), &got); err != nil || got != string([]rune(input)) {
			t.Errorf("decode %q = %q, %v, want %q", jsonQuoted, got, err, string([]rune(input)))
		}
	})
}
