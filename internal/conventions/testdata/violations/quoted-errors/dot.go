package quotederrors

import . "fmt"

func inlinePredicate() bool {
	return func() bool { return Errorf("%q", "path") != nil }()
}

func formatPlain() error {
	return Errorf("%s", "path")
}
