package core

// IndexMutation holds the writer lock for one mutation of the selected index.
// A caller can perform preflight checks and run a mutation method before Close.
type IndexMutation struct {
	vaultPath string
	dbPath    string
	locations []Locations
	release   func()
}

// BeginIndexMutation locks the selected index and checks for interrupted edits.
// The caller must close a successful mutation after it finishes.
func BeginIndexMutation(vaultPath string, locations ...Locations) (*IndexMutation, error) {
	dbPath, err := resolveIndexPath(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	location := selectedLocations(locations)
	release, err := acquireIndexLock(dbPath, location.ConfigFile(vaultPath))
	if err != nil {
		return nil, err
	}
	record, err := readMutationRecord(dbPath)
	if err != nil {
		release()
		return nil, err
	}
	if record != nil {
		release()
		return nil, record
	}
	return &IndexMutation{vaultPath: vaultPath, dbPath: dbPath, locations: []Locations{location}, release: release}, nil
}

func (m *IndexMutation) indexFiles() *indexFileMatcher {
	return newIndexFileMatcher(m.dbPath, selectedLocations(m.locations).DBPath == "")
}

// Close releases the lock for this mutation.
func (m *IndexMutation) Close() {
	m.release()
}
