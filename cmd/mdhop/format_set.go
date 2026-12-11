package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

type setJSONOutput[T string | []string] struct {
	File    string `json:"file"`
	Key     string `json:"key"`
	Value   T      `json:"value"`
	Created bool   `json:"created"`
}

func printSetText(w io.Writer, r *core.SetResult) error {
	output := &textErrorWriter{w: w}
	w = output
	value := escapeText(r.Value)
	if r.List != nil {
		encoded, err := json.Marshal(r.List)
		if err != nil {
			return err
		}
		value = textControls.Replace(string(encoded))
	}
	fmt.Fprintf(w, "set: %s %s=%s\n", escapeText(r.File), escapeText(r.Key), value)
	return output.err
}

func printSetJSON(w io.Writer, r *core.SetResult) error {
	if r.List != nil {
		return encodeJSON(w, setJSONPayload(r, r.List))
	}
	return encodeJSON(w, setJSONPayload(r, r.Value))
}

func setJSONPayload[T string | []string](r *core.SetResult, value T) setJSONOutput[T] {
	return setJSONOutput[T]{
		File:    r.File,
		Key:     r.Key,
		Value:   value,
		Created: r.Created,
	}
}
