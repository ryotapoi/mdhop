package diagnostic

import (
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
)

type Error struct {
	error
	format string
	args   []any
}

func Errorf(format string, args ...any) error {
	return &Error{error: fmt.Errorf(format, args...), format: format, args: args}
}

func (e *Error) Unwrap() error { return e.error }

func (e *Error) Render(escape, normalizeQuote func(string) string, renderError func(error) string) string {
	args := make([]any, len(e.args))
	for i, arg := range e.args {
		switch value := arg.(type) {
		case error:
			args[i] = errors.New(renderError(value))
		default:
			if v := reflect.ValueOf(value); v.Kind() == reflect.String {
				args[i] = stringArgument{v.String(), escape, normalizeQuote}
			} else {
				args[i] = arg
			}
		}
	}
	return fmt.Errorf(e.format, args...).Error()
}

type stringArgument struct {
	value          string
	escape         func(string) string
	normalizeQuote func(string) string
}

func (a stringArgument) Format(w fmt.State, verb rune) {
	switch verb {
	case 'q':
		io.WriteString(w, a.normalizeQuote(fmt.Sprintf(fmt.FormatString(w, verb), a.value)))
	case 's', 'v':
		io.WriteString(w, a.escape(a.value))
	default:
		io.WriteString(w, a.escape(fmt.Sprintf(fmt.FormatString(w, verb), a.value)))
	}
}

func WithGoQuotedValue(message string, offset int) error {
	if offset < 0 || offset > len(message) {
		return errors.New(message)
	}
	quoted, err := strconv.QuotedPrefix(message[offset:])
	if err != nil {
		return errors.New(message)
	}
	value, err := strconv.Unquote(quoted)
	if err != nil {
		return errors.New(message)
	}
	return Errorf("%s%q%s", message[:offset], value, message[offset+len(quoted):])
}
