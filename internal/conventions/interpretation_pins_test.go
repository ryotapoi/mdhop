package conventions

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

const (
	versionsPath = "internal/core/" + testutil.InterpretationVersions
	casesPath    = "internal/core/" + testutil.InterpretationCases
	schemaPath   = "internal/core/testdata/index-schema.golden"
)

func TestInterpretationPinsPreserveHistory(t *testing.T) {
	root := repoRoot(t)
	versions, versionErr := os.ReadFile(filepath.Join(root, versionsPath))
	cases, caseErr := os.ReadFile(filepath.Join(root, casesPath))
	if err := errors.Join(versionErr, caseErr); err != nil {
		t.Fatal(err)
	}
	current, err := testutil.ParseInterpretationPins(string(versions), string(cases))
	if err != nil {
		t.Fatal(err)
	}
	if err := compareInterpretationBaseline(root, os.Getenv(commentBudgetBaseEnv), current); err != nil {
		t.Fatal(err)
	}
}

func compareInterpretationBaseline(root, ref string, current testutil.InterpretationPins) error {
	base, paths, err := comparisonBaseline(root, ref)
	if err != nil {
		return err
	}
	hasVersions := slices.Contains(paths, versionsPath)
	hasCases := slices.Contains(paths, casesPath)
	if !hasVersions && !hasCases {
		if !slices.Contains(paths, schemaPath) {
			return nil
		}
		return compareInitialInterpretationSchema(root, base, current.Versions[len(current.Versions)-1])
	}
	if !hasVersions || !hasCases {
		return fmt.Errorf("baseline %s contains only one interpretation table; set %s to the correct base commit", base, commentBudgetBaseEnv)
	}
	versions, versionErr := conventionGit(root, "cat-file", "blob", base+":"+versionsPath)
	cases, caseErr := conventionGit(root, "cat-file", "blob", base+":"+casesPath)
	if err := errors.Join(versionErr, caseErr); err != nil {
		return fmt.Errorf("cannot read interpretation tables from %s; set %s to an available base commit: %w", base, commentBudgetBaseEnv, err)
	}
	past, err := testutil.ParseInterpretationPins(string(versions), string(cases))
	if err != nil {
		return fmt.Errorf("invalid interpretation tables in baseline %s: %w", base, err)
	}
	return testutil.CheckInterpretationHistory(past, current)
}

func compareInitialInterpretationSchema(root, base string, last testutil.InterpretationVersion) error {
	golden, err := conventionGit(root, "cat-file", "blob", base+":"+schemaPath)
	if err != nil {
		return fmt.Errorf("cannot read index schema from %s; set %s to an available base commit: %w", base, commentBudgetBaseEnv, err)
	}
	header, ddl, _ := strings.Cut(string(golden), "\n")
	versionText, valid := strings.CutPrefix(header, "version ")
	version, err := strconv.Atoi(versionText)
	if !valid || err != nil {
		return fmt.Errorf("baseline %s has an invalid version header in %s", base, schemaPath)
	}
	if last.Number < version || (last.Number == version && last.Schema != testutil.InterpretationDigest(ddl)) {
		return fmt.Errorf("%s: raise indexInterpretationVersion above %d before pinning a changed schema", versionsPath, version)
	}
	return nil
}
