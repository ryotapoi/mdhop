package disk

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

const testPlatformReasonDarwinLinkID = "macOS exposes hard-link identity through getattrlist and cached vnode paths through F_GETPATH"

func TestDistinctLinkIDsWithMisdirectedGetPath(t *testing.T) {
	parent := FromOS(t.TempDir())
	marks := strings.Repeat("\u0315", 30)
	original := Join(parent, "testa"+marks+"\u0300.sqlite")
	alternate := Join(parent, "testa\u0300"+marks+".sqlite")
	other := Join(parent, "other.toml")
	if err := os.WriteFile(original.String(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(alternate.String(), unix.O_EVTONLY|unix.O_CLOEXEC, 0)
	if os.IsNotExist(err) {
		t.Skip("filesystem distinguishes the two spellings")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := os.Link(original.String(), other.String()); err != nil {
		t.Fatal(err)
	}
	otherFile, err := os.Open(other.String())
	if err != nil {
		t.Fatal(err)
	}
	defer otherFile.Close()

	var path [unix.PathMax]byte
	_, _, errno := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), uintptr(unix.F_GETPATH), uintptr(unsafe.Pointer(&path[0])))
	if errno != 0 {
		t.Fatal(errno)
	}
	if got := filepath.Base(unix.ByteSliceToString(path[:])); got != Base(other) {
		t.Skipf("F_GETPATH returned %q after opening the other hard link", got)
	}
	if DistinctLinkIDs(original, alternate) {
		t.Fatal("alternate spelling is reported as an independent link")
	}
	if !DistinctLinkIDs(alternate, other) {
		t.Fatal("independent hard link is reported as the same entry")
	}
}
