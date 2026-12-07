package diagnostic

import "testing"

func TestWithGoQuotedValueOffset(t *testing.T) {
	const prefix = "警告: "
	const message = prefix + `"\141"`
	for _, tt := range []struct {
		name   string
		offset int
		want   string
	}{
		{"beyond end", len(message) + 1, message},
		{"at end", len(message), message},
		{"after multibyte prefix", len(prefix), prefix + `"a"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := WithGoQuotedValue(message, tt.offset).Error(); got != tt.want {
				t.Errorf("diagnostic = %q, want %q", got, tt.want)
			}
		})
	}
}
