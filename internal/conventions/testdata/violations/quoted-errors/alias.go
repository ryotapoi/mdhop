package quotederrors

import formatting "fmt"

func quotedPath() error {
	return (formatting.Errorf)(string("%q"), "path")
}

func allowed(formatting struct{ Errorf func(string, ...any) error }) error {
	return formatting.Errorf("%q", "path")
}

const literalQuoteVerb = "write with %%q"

func allowedLiteralQuoteVerb() error {
	return formatting.Errorf(literalQuoteVerb)
}

func quotedAfterLiteralPercent() error {
	return formatting.Errorf("%%%q", "path")
}
