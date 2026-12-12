package core

func LoadConfig() {}
func WithIndexMutation[T any](f func() T) T { return f() }
