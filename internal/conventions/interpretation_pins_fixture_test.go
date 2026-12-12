package conventions

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

func TestInterpretationPinsHistoryFixtures(t *testing.T) {
	root := t.TempDir()
	runCommentBudgetFixtureGit(t, root, "init", "-q")
	writeCommentBudgetFixture(t, root, "README", "Fixture repository\n")
	withoutPins := commitCommentBudgetFixture(t, root)
	versions := readInterpretationFixture(t, "base", versionsPath, "")
	cases := readInterpretationFixture(t, "base", casesPath, "")
	writeCommentBudgetFixture(t, root, versionsPath, versions)
	partial := commitCommentBudgetFixture(t, root)
	writeCommentBudgetFixture(t, root, casesPath, cases)
	baseline := commitCommentBudgetFixture(t, root)

	for _, tc := range []struct{ name, ref, wantError string }{
		{"base", withoutPins, ""},
		{"base", "unknown-baseline", commentBudgetBaseEnv},
		{"base", partial, "contains only one interpretation table"},
		{"base", baseline, ""},
		{"new-case", baseline, ""},
		{"bump", baseline, ""},
		{"schema-bump", baseline, ""},
		{"case-data-without-bump", baseline, "outside-vault changed; raise"},
		{"case-data-with-undated-bump", baseline, "outside-vault changed; raise"},
		{"changed-schema", baseline, "preserve all recorded version and schema digest rows"},
		{"removed-version", baseline, "preserve all recorded version and schema digest rows"},
		{"reordered-versions", baseline, "expected ascending version"},
		{"duplicate-version", baseline, "expected ascending version"},
		{"deleted-case", baseline, "retain the existing interpretation case outside-vault"},
		{"renamed-case", baseline, "retain the existing interpretation case outside-vault"},
		{"changed-since", baseline, "preserve since_version for unchanged case outside-vault"},
		{"unrecorded-since", baseline, "SHA-256 digests and recorded versions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			versionTable := readInterpretationFixture(t, tc.name, versionsPath, versions)
			caseTable := readInterpretationFixture(t, tc.name, casesPath, cases)
			current, err := testutil.ParseInterpretationPins(versionTable, caseTable)
			if err == nil {
				err = compareInterpretationBaseline(root, tc.ref, current)
			}
			if tc.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("got %v, want error containing %q", err, tc.wantError)
			}
		})
	}
}

func readInterpretationFixture(t *testing.T, name, table, fallback string) string {
	t.Helper()
	path := filepath.Join("testdata", "violations", "interpretation-pins", name, strings.TrimSuffix(filepath.Base(table), ".golden")+".tsv")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) && fallback != "" {
		return fallback
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
