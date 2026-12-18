package disk

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestDirectoryLookupUsesLiteralNames(t *testing.T) {
	for _, test := range []struct {
		name       string
		filesystem uint32
		flags      uint32
		err        error
		want       bool
	}{
		{name: "ext4 without casefold", filesystem: unix.EXT4_SUPER_MAGIC, want: true},
		{name: "f2fs without casefold", filesystem: unix.F2FS_SUPER_MAGIC, want: true},
		{name: "ext4 with casefold", filesystem: unix.EXT4_SUPER_MAGIC, flags: 0x40000000},
		{name: "f2fs with casefold", filesystem: unix.F2FS_SUPER_MAGIC, flags: 0x40000000},
		{name: "flag lookup failed", filesystem: unix.EXT4_SUPER_MAGIC, err: unix.ENOTTY},
		{name: "unsupported filesystem", filesystem: unix.OVERLAYFS_SUPER_MAGIC},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := directoryLookupUsesLiteralNames(test.filesystem, func() (uint32, error) {
				return test.flags, test.err
			})
			if got != test.want {
				t.Fatalf("literal lookup = %t, want %t", got, test.want)
			}
		})
	}
}
