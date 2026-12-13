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

func TestRejectedFlagViolationsForFixture(t *testing.T) {
	fixtureCommand := func(name, rejected string) command {
		return command{name: name, run: func([]string) error {
			flags := flag.NewFlagSet(name, flag.ContinueOnError)
			flags.Bool(rejected, false, "")
			return &commandHelp{flags: flags}
		}}
	}
	fixture := []command{fixtureCommand("move", "force"), fixtureCommand("query", "exclude")}
	want := []string{
		"move has rejected flag --force: strict move rewrites links that would become ambiguous to their pre-move target",
		"query has rejected flag --exclude: hiding results and selecting traversal points are independent filters",
	}
	if got := rejectedFlagViolations(t, fixture); !slices.Equal(got, want) {
		t.Errorf("rejected flag violations = %v, want %v", got, want)
	}
	if got := rejectedFlagViolations(t, fixture[:1]); !slices.Contains(got, "rejected flag table names missing command query") {
		t.Errorf("rejected flag violations omitted the missing command: %v", got)
	}
}
