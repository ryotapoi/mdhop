package caller

import "github.com/ryotapoi/mdhop/internal/core"

func assignFromTest() {
	core.ConcurrentIndexReplayPoint = nil
	core.ConcurrentIndexReplayMentionsLinked = nil
}
