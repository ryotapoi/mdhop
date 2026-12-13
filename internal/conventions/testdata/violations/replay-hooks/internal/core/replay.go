package core

var ConcurrentIndexReplayPoint = func(string) {}
var ConcurrentIndexReplayMentionsLinked func() error

var read = ConcurrentIndexReplayPoint

func change() {
	ConcurrentIndexReplayPoint = func(string) {}
}

func shadow() {
	ConcurrentIndexReplayPoint := read
	ConcurrentIndexReplayPoint = nil
	_ = ConcurrentIndexReplayPoint
}
