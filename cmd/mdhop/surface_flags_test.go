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

func TestCLIFlagsGolden(t *testing.T) {
	var lines []string
	for _, cmd := range commands {
		var help *commandHelp
		if err := cmd.run([]string{"--help"}); !errors.As(err, &help) {
			t.Fatalf("%s --help returned %v, want registered flags", cmd.name, err)
		}
		lines = append(lines, cmd.name)
		help.flags.VisitAll(func(f *flag.Flag) {
			lines = append(lines, fmt.Sprintf("%s --%s", cmd.name, f.Name))
		})
	}
	slices.Sort(lines)
	testutil.CheckGolden(t, "testdata/cli-flags.golden", []byte(strings.Join(lines, "\n")+"\n"), *updateGolden)
}
