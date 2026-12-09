package core

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// The digest of the index schema built by this version. An index from an older
// build with the same version opens as compatible, so a schema change that
// keeps the version fails later with SQL errors instead of asking for a rebuild.
const (
	pinnedSchemaVersion = 29
	pinnedSchemaDigest  = "9455d62524ee398a10d6c7e1db31268b69d99cd3d24c40ffc6f3546debaf31aa"
)

func TestIndexSchemaChangeRaisesInterpretationVersion(t *testing.T) {
	vault := t.TempDir()
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	rows, err := db.Query("SELECT type, name, sql FROM sqlite_master WHERE sql IS NOT NULL ORDER BY type, name")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	hash := sha256.New()
	for rows.Next() {
		var typ, name, ddl string
		if err := rows.Scan(&typ, &name, &ddl); err != nil {
			t.Fatal(err)
		}
		hash.Write([]byte(typ + "\x00" + name + "\x00" + ddl + "\x00"))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	switch {
	case indexInterpretationVersion != pinnedSchemaVersion:
		t.Fatalf("indexInterpretationVersion = %d: set pinnedSchemaVersion = %d and pinnedSchemaDigest = %q", indexInterpretationVersion, indexInterpretationVersion, digest)
	case digest != pinnedSchemaDigest:
		t.Fatalf("index schema digest = %s, pinned %s for version %d: raise indexInterpretationVersion so existing indexes are rebuilt, then update the pin", digest, pinnedSchemaDigest, pinnedSchemaVersion)
	}
}
