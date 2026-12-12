package core

import (
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexfs"
)

var path = indexfs.FromLocation(disk.Path("index"))
