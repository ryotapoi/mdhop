package platform

import (
	"os"
	"os/signal"
	"syscall"
)

func CatchBrokenPipe() func() {
	pending := make(chan os.Signal, 1)
	signal.Notify(pending, syscall.SIGPIPE)
	return func() { signal.Stop(pending) }
}
