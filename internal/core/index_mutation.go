package core

import (
	"github.com/ryotapoi/mdhop/internal/indexfs"
)

// IndexMutation holds the writer lock for one mutation of the selected index.
// A caller can perform preflight checks and run a mutation method before Close.
type IndexMutation struct {
	vaultPath   string
	dbPath      indexfs.Path
	locations   []Locations
	release     func()
	indexFiles  *indexFileMatcher
	interrupted *InterruptedMutation
}

// IndexWritePolicy controls preflight placement checks and interruption handling.
// Its zero value rejects interrupted mutations.
type IndexWritePolicy struct {
	checkPlacement   func(*indexFileMatcher) error
	beforeLockCreate func() error
	recovery         *indexWriteRecovery
}

type indexWriteRecovery struct {
	notify func(*InterruptedMutation)
}

// BeginIndexWrite checks placement, locks the index, and checks for interrupted
// edits. The caller must close a successful writer after it finishes.
func BeginIndexWrite(vaultPath string, policy IndexWritePolicy, locations ...Locations) (*IndexMutation, error) {
	location := selectedLocations(locations)
	dbPath, err := resolveIndexPath(vaultPath, location)
	if err != nil {
		return nil, err
	}
	return beginIndexWrite(vaultPath, dbPath, policy, location)
}

func beginIndexWrite(vaultPath string, dbPath indexfs.Path, policy IndexWritePolicy, location Locations) (*IndexMutation, error) {
	indexFiles, err := newIndexFileMatcher(dbPath, location.DBPath == "")
	if err != nil {
		return nil, err
	}
	if policy.checkPlacement != nil {
		if err := policy.checkPlacement(indexFiles); err != nil {
			return nil, err
		}
	}
	dbPath = indexFiles.dbPath
	release, err := acquireIndexLock(indexFiles, location.ConfigFile(vaultPath), policy.beforeLockCreate)
	if err != nil {
		return nil, err
	}
	acquired := false
	defer func() {
		if !acquired {
			release()
		}
	}()
	record, err := readMutationRecord(dbPath.Disk())
	if err != nil {
		return nil, err
	}
	if record != nil {
		if policy.recovery == nil {
			return nil, record
		}
		if policy.recovery.notify != nil {
			policy.recovery.notify(record)
		}
	}
	acquired = true
	return &IndexMutation{
		vaultPath: vaultPath, dbPath: dbPath, locations: []Locations{location},
		release: release, indexFiles: indexFiles, interrupted: record,
	}, nil
}

// Close releases the lock for this mutation.
func (m *IndexMutation) Close() {
	m.release()
}

// ConfiguredIndexMutation uses the configuration validated under the writer
// lock. Execute it before closing the IndexMutation that loaded it.
type ConfiguredIndexMutation struct {
	mutation *IndexMutation
	snapshot *configSnapshot
}

// LoadConfig validates the selected configuration while the writer holds its lock.
func (m *IndexMutation) LoadConfig() (ConfiguredIndexMutation, error) {
	snapshot, err := readConfigSnapshot(m.vaultPath, m.locations)
	if err != nil {
		return ConfiguredIndexMutation{}, err
	}
	return ConfiguredIndexMutation{mutation: m, snapshot: &snapshot}, nil
}

func (m ConfiguredIndexMutation) loadConfig() (Config, error) {
	snapshot, err := m.snapshot.load(m.mutation.vaultPath, m.mutation.locations)
	return snapshot.config, err
}
