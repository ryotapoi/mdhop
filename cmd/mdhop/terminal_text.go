package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

type terminalText string

var (
	controlEscapePairs = textControlEscapePairs()
	textControls       = strings.NewReplacer(controlEscapePairs...)
	textValue          = strings.NewReplacer(append([]string{`\`, `\\`}, controlEscapePairs...)...)
	quotedTextControls = newQuotedTextControls(controlEscapePairs)
)

func textControlEscapePairs() []string {
	var escapes []string
	for r := rune(0); r <= 0x9f; r++ {
		switch r {
		case '\b':
			escapes = append(escapes, string(r), `\b`)
		case '\t':
			escapes = append(escapes, string(r), `\t`)
		case '\n':
			escapes = append(escapes, string(r), `\n`)
		case '\f':
			escapes = append(escapes, string(r), `\f`)
		case '\r':
			escapes = append(escapes, string(r), `\r`)
		default:
			if r < 0x20 || r >= 0x7f {
				escapes = append(escapes, string(r), fmt.Sprintf(`\u%04x`, r))
			}
		}
	}
	return escapes
}

func newQuotedTextControls(controlPairs []string) *strings.Replacer {
	escapes := []string{`\\`, `\\`}
	for i := 0; i < len(controlPairs); i += 2 {
		quoted := strconv.Quote(controlPairs[i])
		goEscape, textEscape := quoted[1:len(quoted)-1], controlPairs[i+1]
		if goEscape != textEscape {
			escapes = append(escapes, goEscape, textEscape)
		}
	}
	return strings.NewReplacer(escapes...)
}

func escapeText(value string) terminalText {
	return replaceText(value, textValue)
}

func quoteText(value string) terminalText {
	return normalizeTextQuote(strconv.Quote(value))
}

func normalizeTextQuote(quoted string) terminalText {
	return terminalText(quotedTextControls.Replace(quoted))
}

func quoteJSONText(value string) terminalText {
	quoted, _ := json.Marshal(value)
	return terminalText(textControls.Replace(string(quoted)))
}

func replaceText(value string, replacer *strings.Replacer) terminalText {
	if utf8.ValidString(value) {
		return terminalText(replacer.Replace(value))
	}
	var out strings.Builder
	start := 0
	for i := 0; i < len(value); {
		r, width := utf8.DecodeRuneInString(value[i:])
		if r == utf8.RuneError && width == 1 {
			out.WriteString(replacer.Replace(value[start:i]))
			fmt.Fprintf(&out, `\x%02x`, value[i])
			start = i + 1
		}
		i += width
	}
	out.WriteString(replacer.Replace(value[start:]))
	return terminalText(out.String())
}
