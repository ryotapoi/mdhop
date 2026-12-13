package main

import "io"

func printStoredJSON(w io.Writer) error { return encodeJSON(w, []string{}) }
func printCacheListText(w io.Writer)    { io.WriteString(w, "/cache\n") }
