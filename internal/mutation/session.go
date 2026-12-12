package mutation

import (
	"errors"
	"sync"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
)

var errInactiveSession = errors.New("mutation session is outside its callback")

type IndexLockError struct{ cause error }

func (e *IndexLockError) Error() string { return e.cause.Error() }
func (e *IndexLockError) Unwrap() error { return e.cause }

type Session[C any] struct {
	state *indexSession[C]
}

type indexSession[C any] struct {
	inFlight sync.WaitGroup
	mu       sync.Mutex
	active   bool
	executed bool
	vault    disk.Path
	index    indexfs.Path
	config   func() (C, error)
}

func WithIndexMutation[C any](vault disk.Path, index, lockPath indexfs.Path, placement LockPlacement, loadConfig func() (C, error), operation func(*Session[C]) error) error {
	release, err := acquireIndexLock(lockPath, placement)
	if err != nil {
		return &IndexLockError{cause: err}
	}
	defer release()
	record, err := ReadInterruptedMutation(index.Disk())
	if err != nil {
		return err
	}
	if record != nil {
		return record
	}
	state := &indexSession[C]{active: true, vault: vault, index: index, config: sync.OnceValues(loadConfig)}
	defer func() {
		state.mu.Lock()
		state.active = false
		state.mu.Unlock()
		state.inFlight.Wait()
	}()
	return operation(&Session[C]{state: state})
}

func (s *Session[C]) Check() error {
	if s == nil || s.state == nil {
		return errInactiveSession
	}
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	if !s.state.active {
		return errInactiveSession
	}
	if s.state.executed {
		return errors.New("mutation: Execute called twice in one session")
	}
	return nil
}

func (s *Session[C]) Config() (config C, err error) {
	if s == nil || s.state == nil {
		return config, errInactiveSession
	}
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	if !s.state.active {
		return config, errInactiveSession
	}
	return s.state.config()
}
