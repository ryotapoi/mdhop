package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

type setJSONOutput[T string | jsonList[string]] struct {
	File    string `json:"file"`
	Key     string `json:"key"`
	Value   T      `json:"value"`
	Created bool   `json:"created"`
}

func printSetText(w *textErrorWriter, r *core.SetResult) error {
	var value terminalText
	switch set := r.Value.(type) {
	case core.SetScalar:
		value = escapeText(string(set))
	case core.SetSequence:
		encoded, err := json.Marshal(jsonArray([]string(set)))
		if err != nil {
			return err
		}
		value = terminalText(textControls.Replace(string(encoded)))
	default:
		return fmt.Errorf("unsupported set value %T", set)
	}
	fmt.Fprintf(w, "set: %s %s=%s\n", escapeText(r.File), escapeText(r.Key), value)
	return w.err
}

func printSetJSON(w io.Writer, r *core.SetResult) error {
	switch set := r.Value.(type) {
	case core.SetScalar:
		return encodeJSON(w, setJSONPayload(r, string(set)))
	case core.SetSequence:
		return encodeJSON(w, setJSONPayload(r, jsonArray([]string(set))))
	default:
		return fmt.Errorf("unsupported set value %T", set)
	}
}

func setJSONPayload[T string | jsonList[string]](r *core.SetResult, value T) setJSONOutput[T] {
	return setJSONOutput[T]{
		File:    r.File,
		Key:     r.Key,
		Value:   value,
		Created: r.Created,
	}
}
