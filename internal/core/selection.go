package core

type Selection[T any] struct {
	value    T
	selected bool
}

func Select[T any](value T) Selection[T] {
	return Selection[T]{value: value, selected: true}
}

func (s Selection[T]) IsSelected() bool {
	return s.selected
}

func (s Selection[T]) Value() T {
	return s.value
}
