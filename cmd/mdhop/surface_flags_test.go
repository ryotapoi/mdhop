package main

import (
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

var updateGolden = flag.Bool(testutil.GoldenUpdateFlag, false, testutil.GoldenUpdateHelp)

func TestCommandFlagsPinned(t *testing.T) {
	var lines []string
	for _, cmd := range commands {
		lines = append(lines, cmd.name)
		registeredFlags(t, cmd).VisitAll(func(f *flag.Flag) {
			lines = append(lines, fmt.Sprintf("%s --%s", cmd.name, f.Name))
		})
	}
	slices.Sort(lines)
	testutil.CheckGolden(t, "testdata/cli-flags.golden", []byte(strings.Join(lines, "\n")+"\n"), *updateGolden)
}

func registeredFlags(t *testing.T, cmd command) *flag.FlagSet {
	t.Helper()
	var help *commandHelp
	if err := cmd.run([]string{"--help"}); !errors.As(err, &help) {
		t.Fatalf("%s --help returned %v, want registered flags", cmd.name, err)
	}
	return help.flags
}

func TestRejectedFlagsAbsent(t *testing.T) {
	for _, violation := range rejectedFlagViolations(t, commands) {
		t.Error(violation)
	}
}

func rejectedFlagViolations(t *testing.T, commands []command) []string {
	t.Helper()
	rejected := []struct {
		command, flag, reason string
	}{
		{"move", "force", "strict move rewrites links that would become ambiguous to their pre-move target"},
		{"query", "exclude", "hiding results and selecting traversal points are independent filters"},
	}
	var violations []string
	for _, row := range rejected {
		i := slices.IndexFunc(commands, func(cmd command) bool { return cmd.name == row.command })
		if i < 0 {
			violations = append(violations, fmt.Sprintf("rejected flag table names missing command %s", row.command))
			continue
		}
		if registeredFlags(t, commands[i]).Lookup(row.flag) != nil {
			violations = append(violations, fmt.Sprintf("%s has rejected flag --%s: %s", row.command, row.flag, row.reason))
		}
	}
	return violations
}
