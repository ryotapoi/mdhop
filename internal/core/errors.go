package core

import (
	"errors"

	"github.com/ryotapoi/mdhop/internal/resolution"

	"github.com/ryotapoi/mdhop/internal/mutation"
)

// Sentinel errors that internal/core wraps with operation-specific context.
// Callers check them with errors.Is.
var (
	ErrIndexNotFound         = errors.New("index not found")
	ErrIndexRequiresRebuild  = errors.New("index requires rebuild")
	ErrIndexTooNew           = errors.New("use a newer version of mdhop")
	ErrFileNotRegistered     = errors.New("file not registered")
	ErrFileNotFound          = errors.New("file not found")
	ErrSourceFileMissing     = errors.New("source file not found on disk")
	ErrFileAlreadyRegistered = errors.New("file already registered")
	ErrAlreadyRegistered     = errors.New("destination already registered")
	ErrAlreadyExistsOnDisk   = mutation.ErrAlreadyExistsOnDisk
	ErrAmbiguousLink         = resolution.ErrAmbiguousLink
	ErrAmbiguousName         = errors.New("ambiguous name")
	ErrLinkNotFound          = errors.New("link not found")
	ErrEntryNotFound         = errors.New("entry not found")
	ErrLinkEscapesVault      = resolution.ErrLinkEscapesVault
	ErrSourceStale           = errors.New("source file is stale")
	ErrMovedFileStale        = errors.New("moved file is stale")
	ErrAddingMakesAmbiguous  = errors.New("adding files would make existing links ambiguous")
)

type indexRebuildError struct{ error }

func (e indexRebuildError) Is(target error) bool {
	return target == ErrIndexRequiresRebuild
}

func (e indexRebuildError) Unwrap() error { return e.error }
