package core

import "github.com/ryotapoi/mdhop/internal/indexdb"

var ConcurrentIndexReplayPoint func(name string)

var ConcurrentIndexReplayMentionsLinked func(*indexdb.Reader) error

func replayPoint(name string) {
	if hook := ConcurrentIndexReplayPoint; hook != nil {
		hook(name)
	}
}

func beforeIndexOpen() { replayPoint("index-version") }
