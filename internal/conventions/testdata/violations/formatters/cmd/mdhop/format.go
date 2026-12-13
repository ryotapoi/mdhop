package main

import "io"

func main() {}

type jsonList[T any] struct{ items []T }
type optional[T any] struct{ value *T }
type selection[T any] struct{ optional[T] }

func encodeJSON(w io.Writer, payload any) error { return nil }

type HiddenSlice []string
type RawAlias = []int
type WrappedAlias = optional[[]int]

type Embedded struct {
	Promoted []string
	Ignored  []string `json:"-"`
}

func printBadJSON(w io.Writer) error {
	type Local struct {
		*Embedded
		Pointer    *RawAlias
		Containers map[string][2][]bool
		Wrapped    WrappedAlias
		Named      HiddenSlice
		Allowed    selection[jsonList[string]]
	}
	return encodeJSON(w, Local{})
}

type textErrorWriter struct{ io.Writer }
type textWriter = *textErrorWriter

func printGoodText(w textWriter) error { return nil }
func printBadText(w io.Writer) error   { return nil }
func printValueText(w textErrorWriter) {}
func writeBadText()                    {}
func printGraphDot(w io.Writer) error  { return nil }

func printQueryPageText(w *textErrorWriter) {
	writeQueryPageNumberText(w)
}

func writeQueryPageNumberText(w io.Writer) {
	io.WriteString(w, "  limit: null\n")
}
