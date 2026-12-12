package violations

import "os"

var (
	_ = os.Exit //nolint // This intentionally omits the linter name.
	_ = os.Exit //nolint:forbidigo
	_ = os.Exit //nolint:forbidigo //
	_ = os.Exit //nolint:forbidigo // The fixture needs an effective, documented exception.
	_ = os.Exit //nolint:forbidigo,nolintlint
	_ = os.Exit ///nolint
)
