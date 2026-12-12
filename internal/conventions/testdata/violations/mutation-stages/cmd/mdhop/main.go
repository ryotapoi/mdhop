package main

import "github.com/ryotapoi/mdhop/internal/core"

func main() {
	read := core.LoadConfig
	readAgain := read
	start := core.WithIndexMutation[int]
	start(func() int {
		readAgain()
		return 0
	})
	core.WithIndexMutation(func() int {
		read := core.LoadConfig
		read()
		return 0
	})
}
