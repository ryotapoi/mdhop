package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
)

type decimalInt int

func (i *decimalInt) String() string { return strconv.Itoa(int(*i)) }

func (i *decimalInt) Set(s string) error {
	value, err := strconv.Atoi(s)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) {
			return errors.New("value out of range")
		}
		return errors.New("parse error")
	}
	*i = decimalInt(value)
	return nil
}

func decimalIntFlag(fs *flag.FlagSet, name string, defaultValue int, usage string) *int {
	value := decimalInt(defaultValue)
	fs.Var(&value, name, usage)
	return (*int)(&value)
}

// multiString implements flag.Value for repeated flags.
type multiString []string

func (m *multiString) String() string { return strings.Join(*m, ",") }
func (m *multiString) Set(v string) error {
	*m = append(*m, v)
	return nil
}

type commandHelp struct {
	flags *flag.FlagSet
}

func (h *commandHelp) Error() string { return flag.ErrHelp.Error() }
func (h *commandHelp) Unwrap() error { return flag.ErrHelp }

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
		usage()
		if errors.Is(err, flag.ErrHelp) {
			return &commandHelp{flags: fs}
		}
		return flagDiagnostic(err)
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
