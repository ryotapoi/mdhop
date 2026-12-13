package core

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/testutil"
)

var updateGolden = flag.Bool(testutil.GoldenUpdateFlag, false, testutil.GoldenUpdateHelp)

func TestIndexSchemaChangeRaisesInterpretationVersion(t *testing.T) {
	const golden = "testdata/index-schema.golden"
	ddl := currentIndexDDL(t)
	current := fmt.Sprintf("version %d\n%s", indexdb.InterpretationVersion, ddl)
	previous, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if *updateGolden {
		header, previousDDL, _ := strings.Cut(string(previous), "\n")
		version, valid := strings.CutPrefix(header, "version ")
		oldVersion, err := strconv.Atoi(version)
		if !valid || err != nil {
			t.Fatalf("%s has invalid version header %q", golden, header)
		}
		if indexdb.InterpretationVersion < oldVersion || (indexdb.InterpretationVersion == oldVersion && ddl != previousDDL) {
			t.Fatalf("raise indexdb.InterpretationVersion above %d before updating %s", oldVersion, golden)
		}
		if err := os.WriteFile(golden, []byte(current), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if current != string(previous) {
		t.Errorf("%s differs. Edge counts and headings are derived values and must not be stored in the index. Count edges at query time and read headings from the target note during anchor checks to avoid keeping duplicate data in sync. For an intentional schema change, raise indexdb.InterpretationVersion and run go test ./internal/core -update to update the schema golden and append a record to testdata/interpretation-versions.golden.\nwant:\n%s\ngot:\n%s", golden, previous, current)
	}
}

func currentIndexDDL(t *testing.T) string {
	t.Helper()
	vault := t.TempDir()
	if _, err := Build(vault); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, dbPath(vault))
	defer db.Close()
	version, err := indexdb.Version(db)
	if err != nil || version != indexdb.InterpretationVersion {
		t.Fatalf("built index version = %d (%v), want %d", version, err, indexdb.InterpretationVersion)
	}
	rows, err := db.Query("SELECT type, name, sql FROM sqlite_master WHERE sql IS NOT NULL ORDER BY type, name")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var ddl strings.Builder
	for rows.Next() {
		var typ, name, statement string
		if err := rows.Scan(&typ, &name, &statement); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&ddl, "%s %s %s\n", typ, name, strconv.Quote(statement))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return ddl.String()
}
