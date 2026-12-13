package main

import (
	"encoding/json"

	"github.com/ryotapoi/mdhop/internal/core"
)

type jsonList[T any] struct {
	items []T
	null  bool
}

func jsonArray[T any](items []T) jsonList[T] {
	return jsonList[T]{items: items}
}

func nullableJSONList[T any](items []T) jsonList[T] {
	return jsonList[T]{items: items, null: items == nil}
}

func (list jsonList[T]) MarshalJSON() ([]byte, error) {
	switch {
	case list.null:
		return []byte("null"), nil
	case list.items == nil:
		return []byte("[]"), nil
	default:
		return json.Marshal(list.items)
	}
}

type optional[T any] struct {
	value *T
}

func optionalPointer[T any](value *T) optional[T] {
	return optional[T]{value: value}
}

func (o optional[T]) IsZero() bool {
	return o.value == nil
}

func (o optional[T]) MarshalJSON() ([]byte, error) {
	return json.Marshal(o.value)
}

type selection[T any] struct {
	optional[T]
}

func selected[T any](value T) selection[T] {
	return selection[T]{optionalPointer(&value)}
}

func selectJSONList[S, T any](values []S, convert func([]S) jsonList[T]) selection[jsonList[T]] {
	if values == nil {
		return selection[jsonList[T]]{}
	}
	return selected(convert(values))
}

func mapJSONLists[K comparable, T any](values map[K][]T) map[K]jsonList[T] {
	out := make(map[K]jsonList[T], len(values))
	for key, items := range values {
		out[key] = nullableJSONList(items)
	}
	return out
}

func mapSelection[S, T any](value core.Selection[S], convert func(S) T) selection[T] {
	if value.IsSelected() {
		return selected(convert(value.Value()))
	}
	return selection[T]{}
}
