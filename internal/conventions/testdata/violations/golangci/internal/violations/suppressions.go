package violations

import "os"

var (
	_ = os.Open //nolint // This intentionally omits the linter name.
	_ = os.Open //nolint:forbidigo
	_ = os.Open //nolint:forbidigo //
	_ = os.Open //nolint:forbidigo // The fixture needs an effective, documented exception.
	_ = os.Open //nolint:forbidigo,nolintlint
	_ = os.Open ///nolint
)
