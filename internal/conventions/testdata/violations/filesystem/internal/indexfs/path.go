package indexfs

import "github.com/ryotapoi/mdhop/internal/disk"

type Path struct{}

func FromLocation(disk.Path) Path { return Path{} }
