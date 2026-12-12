package mutation

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type ScanSession struct {
	state *scanState
}

type scanState struct {
	mu               sync.Mutex
	active, executed bool
	vault            disk.Path
	inputs           map[vaultpath.Path]bool
}

type ScanInput struct {
	path  vaultpath.Path
	owner *scanState
}

type ScanRewrite struct {
	input             ScanInput
	original, content []byte
	info              os.FileInfo
	diskPath          disk.Path
}

func WithScan(vault disk.Path, operation func(*ScanSession) error) error {
	state := &scanState{active: true, vault: vault}
	defer func() {
		state.mu.Lock()
		defer state.mu.Unlock()
		state.active = false
	}()
	return operation(&ScanSession{state: state})
}

func (s *ScanSession) Prepare(paths []vaultpath.Path) error {
	if s == nil || s.state == nil {
		return errInactiveSession
	}
	state := s.state
	state.mu.Lock()
	defer state.mu.Unlock()
	if !state.active || state.inputs != nil {
		return errors.New("mutation scan inputs have already been prepared or the session has ended")
	}
	state.inputs = make(map[vaultpath.Path]bool, len(paths))
	for _, path := range paths {
		state.inputs[path] = true
	}
	return nil
}

func (s *ScanSession) Input(path vaultpath.Path) (ScanInput, error) {
	if s == nil || s.state == nil {
		return ScanInput{}, errInactiveSession
	}
	state := s.state
	state.mu.Lock()
	defer state.mu.Unlock()
	if !state.active || !state.inputs[path] {
		return ScanInput{}, fmt.Errorf("scan rewrite target is outside the prepared input set: %s", path)
	}
	return ScanInput{path: path, owner: state}, nil
}

func (s *ScanSession) Rewrite(input ScanInput, path disk.Path, original, content []byte, info os.FileInfo) (ScanRewrite, error) {
	checked, err := s.Input(input.path)
	if err != nil {
		return ScanRewrite{}, err
	}
	if input != checked || content == nil || info == nil {
		return ScanRewrite{}, fmt.Errorf("scan rewrite for %s has no prepared content or belongs to another session", input.path)
	}
	relative, err := disk.Rel(s.state.vault, path)
	if err != nil || vaultpath.Normalize(relative) != input.path {
		return ScanRewrite{}, fmt.Errorf("scan rewrite disk path %s does not match prepared input %s", path, input.path)
	}
	return ScanRewrite{input: input, original: slices.Clone(original), content: slices.Clone(content), info: info, diskPath: path}, nil
}

func (s *ScanSession) Execute(rewrites []ScanRewrite) error {
	if s == nil || s.state == nil {
		return errInactiveSession
	}
	state := s.state
	state.mu.Lock()
	defer state.mu.Unlock()
	if !state.active {
		return errInactiveSession
	}
	if state.executed {
		return errors.New("mutation: Execute called twice in one scan session")
	}
	candidates := make([]Rewrite, 0, len(rewrites))
	for _, rewrite := range rewrites {
		if rewrite.input.owner != state {
			return fmt.Errorf("scan rewrite for %s belongs to another session", rewrite.input.path)
		}
		candidates = append(candidates, Rewrite{Path: rewrite.input.path, FullPath: rewrite.diskPath, Original: rewrite.original, Content: rewrite.content, Info: rewrite.info})
	}
	state.executed = true
	if err := ValidateRewrites(state.vault, candidates); err != nil {
		return err
	}
	_, backups, err := WriteRewrites(candidates)
	if err != nil {
		return WrapRollbackFailures(err, RestoreBackupFiles(state.vault, backups))
	}
	return nil
}
