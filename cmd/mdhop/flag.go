package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
)

// multiString implements flag.Value for repeated flags.
type multiString []string

func (m *multiString) String() string { return strings.Join(*m, ",") }
func (m *multiString) Set(v string) error {
	*m = append(*m, v)
	return nil
}

// parseFlags rejects positional arguments and explicit empty location paths before processing.
func parseFlags(fs *flag.FlagSet, args []string) error {
	output := fs.Output()
	usage := fs.Usage
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	err := fs.Parse(args)
	fs.SetOutput(output)
	fs.Usage = usage
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			err = flagDiagnostic(err)
			fmt.Fprintln(output, formatDiagnostic(err))
		}
		usage()
		return err
	}
	if fs.NArg() != 0 {
		return diagnostic.Errorf("unexpected positional argument: %q", fs.Arg(0))
	}
	var locationErr error
	fs.Visit(func(f *flag.Flag) {
		if locationErr == nil && (f.Name == "db" || f.Name == "config") && f.Value.String() == "" {
			locationErr = fmt.Errorf("--%s requires a nonempty path", f.Name)
		}
	})
	return locationErr
}

func flagDiagnostic(err error) error {
	message := err.Error()
	for _, prefix := range []string{"invalid value ", "invalid boolean value "} {
		if strings.HasPrefix(message, prefix) {
			return diagnostic.WithGoQuotedValue(message, len(prefix))
		}
	}
	return err
}
