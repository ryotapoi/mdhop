See [the existing source](known.go).
The platform implementation is in `known_windows.go` as `platformName`.
The field is `visibleField`.
Run `go test -run '^TestPresentVariant$'`.
See [the removed source](deleted.go).
The missing file is `deleted.go`.
The missing declaration is `missingName`.
Run `go test -run '^TestAbsent$'`.
The prefix is not the test `TestPresent`.
The variable is not a test `TestValue`.
The method is not a test `TestMethod`.
The plain function is not a test `TestWrongSignature`.
The production function is not a test `TestProduction`.
