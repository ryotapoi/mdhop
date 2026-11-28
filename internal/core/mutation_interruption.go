package core

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const (
	mutationRecordSuffix = ".mutation.json"
	mutationRecordKind   = "mdhop-mutation-v1"
)

// InterruptedMutation describes the last vault-writing operation recorded for an index.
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
	return m.Kind == mutationRecordKind && !m.StartedAt.IsZero() && len(m.Files) > 0 &&
		bytes.HasPrefix(bytes.TrimSpace(m.Args), []byte("{")) &&
		!slices.Contains(m.Files, "")
}

func readMutationRecord(dbPath string) (*InterruptedMutation, error) {
	path := dbPath + mutationRecordSuffix
	entry, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !entry.Mode().IsRegular() {
		return nil, nil
	}
	data, err := os.ReadFile(path)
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

// CheckInterruptedMutation reports a previous vault edit before preparing an index mutation.
func CheckInterruptedMutation(vaultPath string, locations ...Locations) error {
	dbPath, err := resolveDBPath(vaultPath, locations...)
	if err != nil {
		return err
	}
	return checkInterruptedMutationAt(dbPath)
}

func checkInterruptedMutationAt(dbPath string) error {
	record, err := readMutationRecord(dbPath)
	if err != nil {
		return err
	}
	if record != nil {
		return record
	}
	return nil
}

func openMutationDB(vaultPath string, locations ...Locations) (*sql.DB, string, error) {
	dbPath, err := resolveDBPath(vaultPath, locations...)
	if err != nil {
		return nil, "", err
	}
	if err := checkInterruptedMutationAt(dbPath); err != nil {
		return nil, "", err
	}
	db, err := openDBCheckedAt(dbPath)
	return db, dbPath, err
}

func startMutationRecord(dbPath, op string, args any, files []string) (string, error) {
	if len(files) == 0 {
		return "", nil
	}
	encodedArgs, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	slices.Sort(files)
	record := InterruptedMutation{
		Kind: mutationRecordKind, Op: op, Args: encodedArgs, StartedAt: time.Now().UTC(), Files: slices.Compact(files),
	}
	path := dbPath + mutationRecordSuffix
	if _, err := os.Lstat(path); err == nil {
		return "", fmt.Errorf("mutation record path already exists: %q. Check this file and move it to another path before retrying", path)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	writeErr := json.NewEncoder(temp).Encode(record)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return "", fmt.Errorf("write mutation record: %w", err)
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return "", fmt.Errorf("publish mutation record: %w", err)
	}
	return path, nil
}

func removeMutationRecord(path string) error {
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove mutation record: %w", err)
	}
	return nil
}

func finishMutationRecord(path string, succeeded bool, resultErr *error) {
	if !succeeded {
		var rollbackErr *failedMutationRollback
		if *resultErr == nil || errors.As(*resultErr, &rollbackErr) {
			return
		}
		var conflict *forwardRewriteConflict
		if errors.As(*resultErr, &conflict) && conflict.partial {
			return
		}
	}
	if err := removeMutationRecord(path); err != nil {
		*resultErr = errors.Join(*resultErr, err)
	}
}

func clearPublishedMutationRecord(dbPath string, record *InterruptedMutation) error {
	if record == nil {
		return nil
	}
	current, err := readMutationRecord(dbPath)
	if err == nil && current != nil && os.SameFile(record.entry, current.entry) && bytes.Equal(record.data, current.data) {
		err = removeMutationRecord(dbPath + mutationRecordSuffix)
	}
	if err != nil {
		return fmt.Errorf("index published at %s: %w", dbPath, err)
	}
	return nil
}

func rewriteFiles(prepared []preparedFileRewrite) []string {
	files := make([]string, 0, len(prepared))
	for _, file := range prepared {
		files = append(files, file.path)
	}
	return files
}
