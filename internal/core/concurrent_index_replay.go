package core

import "database/sql"

// ConcurrentIndexReplayPoint pauses an operation in a replay test child process.
// It is set before running a command and left nil in production.
var ConcurrentIndexReplayPoint func(name string)

// ConcurrentIndexReplayMentionsLinked probes and pauses the active read transaction
// at the mentions-linked point in a replay test child process. It is nil in production.
var ConcurrentIndexReplayMentionsLinked func(*sql.Tx) error

func replayPoint(name string) {
	if hook := ConcurrentIndexReplayPoint; hook != nil {
		hook(name)
	}
}
