package core

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

const indexHardlinksSuffix = ".index-links.json"
const indexHardlinksKind = "mdhop-index-links"

type indexFileIdentity struct {
	Device uint64
	File   uint64
	Mtime  int64
	Size   int64
}

type indexHardlinksRecord struct {
	Kind  string              `json:"kind"`
	Files []indexFileIdentity `json:"files"`
}

func loadIndexHardlinks(dbPath string) (map[indexFileIdentity]bool, error) {
	path := dbPath + indexHardlinksSuffix
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("index hardlink record is not a regular file: %s", path)
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record indexHardlinksRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, fmt.Errorf("read index hardlink record %s: %w", path, err)
	}
	if record.Kind != indexHardlinksKind {
		return nil, fmt.Errorf("unrecognized index hardlink record: %s", path)
	}
	files := make(map[indexFileIdentity]bool, len(record.Files))
	for _, file := range record.Files {
		files[file] = true
	}
	return files, nil
}

func saveIndexHardlinks(dbPath string, links map[indexFileIdentity]bool) error {
	path := dbPath + indexHardlinksSuffix
	if len(links) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	record := indexHardlinksRecord{Kind: indexHardlinksKind}
	for file := range links {
		record.Files = append(record.Files, file)
	}
	slices.SortFunc(record.Files, func(a, b indexFileIdentity) int {
		return cmp.Or(cmp.Compare(a.Device, b.Device), cmp.Compare(a.File, b.File),
			cmp.Compare(a.Mtime, b.Mtime), cmp.Compare(a.Size, b.Size))
	})
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	writeErr := json.NewEncoder(tmp).Encode(record)
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
