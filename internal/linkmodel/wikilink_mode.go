package linkmodel

import "github.com/ryotapoi/mdhop/internal/diagnostic"

type WikilinkMode string

const (
	WikilinkStrict  WikilinkMode = "strict"
	WikilinkNearest WikilinkMode = "nearest"
	WikilinkOff     WikilinkMode = "off"
)

func ParseWikilinkMode(value string) (WikilinkMode, error) {
	mode := WikilinkMode(value)
	switch mode {
	case WikilinkStrict, WikilinkNearest, WikilinkOff:
		return mode, nil
	default:
		return "", diagnostic.Errorf("invalid wikilink mode %q (must be strict, nearest, or off)", value)
	}
}

func (mode WikilinkMode) RecognizesWikilinks() bool {
	return mode != WikilinkOff
}

func (mode WikilinkMode) UsesNearestBasename() bool {
	return mode == WikilinkNearest || mode == WikilinkOff
}
