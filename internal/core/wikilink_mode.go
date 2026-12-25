package core

import (
	"os"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
)

const defaultWikilinkMode = linkmodel.WikilinkNearest

type buildWikilinkMode struct {
	explicit *linkmodel.WikilinkMode
	legacy   disk.Path
	full     bool
}

func (selection buildWikilinkMode) selectMode(config *linkmodel.WikilinkMode, destination disk.Path) (linkmodel.WikilinkMode, error) {
	override := selection.explicit
	if override == nil {
		override = config
	}
	if selection.legacy != (disk.Path{}) {
		mode, err := indexdb.ProbeWikilinkMode(selection.legacy, false, true, nil)
		if err != nil {
			return "", err
		}
		if mode != "" {
			override = &mode
		}
	}
	readOnly := false
	if selection.full {
		info, err := disk.Lstat(destination)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		readOnly = info != nil && info.Mode()&os.ModeSymlink != 0
	}
	mode, err := indexdb.ProbeWikilinkMode(destination, readOnly, selection.full, override)
	if err != nil {
		return "", err
	}
	if override != nil {
		return *override, nil
	}
	if mode == "" {
		return defaultWikilinkMode, nil
	}
	return mode, nil
}
