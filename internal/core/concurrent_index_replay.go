package core

import "github.com/ryotapoi/mdhop/internal/indexdb"

// ConcurrentIndexReplayPoint pauses an operation in a replay test child process.
var ConcurrentIndexReplayPoint func(name string)

// ConcurrentIndexReplayMentionsLinked probes and pauses the active read transaction
// at the mentions-linked point in a replay test child process.
var ConcurrentIndexReplayMentionsLinked func(*indexdb.Reader) error

func replayPoint(name string) {
	if hook := ConcurrentIndexReplayPoint; hook != nil {
		hook(name)
	}
}

func beforeIndexOpen() { replayPoint("index-version") }
