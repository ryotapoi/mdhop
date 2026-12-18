package mutation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
)

const (
	RecordSuffix = ".mutation.json"
	RecordKind   = "mdhop-mutation-v1"
)

type InterruptedMutation struct {
	Kind      string          `json:"kind"`
	Op        string          `json:"op"`
	Args      json.RawMessage `json:"args"`
	StartedAt time.Time       `json:"started_at"`
	Files     []string        `json:"files"`

	entry os.FileInfo
	data  []byte
}

func (m *InterruptedMutation) Error() string {
	return fmt.Sprintf("interrupted mutation %q", m.Op)
}

func (m *InterruptedMutation) valid() bool {
	switch m.Op {
	case "move", "add", "disambiguate", "delete", "set":
	default:
		return false
	}
	return m.Kind == RecordKind && !m.StartedAt.IsZero() && len(m.Files) > 0 &&
		bytes.HasPrefix(bytes.TrimSpace(m.Args), []byte("{")) &&
		!slices.Contains(m.Files, "")
}

func ReadInterruptedMutation(dbPath disk.Path) (*InterruptedMutation, error) {
	path := disk.Append(dbPath, RecordSuffix)
	entry, err := disk.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !entry.Mode().IsRegular() {
		return nil, nil
	}
	data, err := disk.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record InterruptedMutation
	if err := json.Unmarshal(data, &record); err != nil || !record.valid() {
		return nil, nil
	}
	record.entry, record.data = entry, data
	return &record, nil
}

func StartMutationRecord(dbPath indexfs.Path, op string, args any, files []string) (indexfs.Path, error) {
	if len(files) == 0 {
		return indexfs.Path{}, nil
	}
	encodedArgs, err := json.Marshal(args)
	if err != nil {
		return indexfs.Path{}, err
	}
	slices.Sort(files)
	record := InterruptedMutation{
		Kind: RecordKind, Op: op, Args: encodedArgs, StartedAt: time.Now().UTC(), Files: slices.Compact(files),
	}
	path := dbPath.WithSuffix(RecordSuffix)
	if _, err := disk.Lstat(path.Disk()); err == nil {
		return indexfs.Path{}, diagnostic.Errorf("mutation record path already exists: %q. Check this file and move it to another path before retrying", path)
	} else if !os.IsNotExist(err) {
		return indexfs.Path{}, err
	}
	temp, temporary, err := indexfs.CreateTemp(path.Parent(), disk.Base(path.Disk())+indexfs.TempSuffix+"*")
	if err != nil {
		return indexfs.Path{}, err
	}
	defer indexfs.Remove(temporary)
	writeErr := json.NewEncoder(temp).Encode(record)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return indexfs.Path{}, fmt.Errorf("write mutation record: %w", err)
	}
	if err := indexfs.Rename(temporary, path); err != nil {
		return indexfs.Path{}, fmt.Errorf("publish mutation record: %w", err)
	}
	return path, nil
}

func RemoveMutationRecord(path indexfs.Path) error {
	if path == (indexfs.Path{}) {
		return nil
	}
	if err := indexfs.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove mutation record: %w", err)
	}
	return nil
}

func clearPublishedMutationRecord(dbPath indexfs.Path, record *InterruptedMutation, beforeCleanup func()) error {
	if record == nil {
		return nil
	}
	if beforeCleanup != nil {
		beforeCleanup()
	}
	current, err := ReadInterruptedMutation(dbPath.Disk())
	if err == nil && current != nil && os.SameFile(record.entry, current.entry) && bytes.Equal(record.data, current.data) {
		err = RemoveMutationRecord(dbPath.WithSuffix(RecordSuffix))
	}
	if err != nil {
		return fmt.Errorf("index published at %s: %w", dbPath, err)
	}
	return nil
}
