package platform

import "errors"

var ErrIndexLocked = errors.New("index is being updated by another mdhop process")
