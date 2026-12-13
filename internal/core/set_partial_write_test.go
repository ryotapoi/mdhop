//go:build darwin || linux

package core

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

const testPlatformReasonSetPartialWrite = "partial-write injection requires POSIX file-size limits and signals"

func TestSetPartialWriteKeepsOriginalAndIndex(t *testing.T) {
	const vaultEnv = "MDHOP_TEST_SET_WRITE_LIMIT_VAULT"
	const indexEnv = "MDHOP_TEST_SET_WRITE_LIMIT_INDEX"
	options := SetOptions{File: "A.md", Key: "status", Value: SetScalar("ready")}
	if vault := os.Getenv(vaultEnv); vault != "" {
		const limit = 4096
		signal.Ignore(syscall.SIGXFSZ)
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: limit, Max: limit}); err != nil {
			t.Fatal(err)
		}
		if _, err := runMutationSet(t, vault, options, Locations{DBPath: os.Getenv(indexEnv)}); !errors.Is(err, syscall.EFBIG) {
			t.Fatalf("set error = %v, want %v", err, syscall.EFBIG)
		}
		return
	}

	vault := t.TempDir()
	original := "---\nstatus: draft\n---\n" + strings.Repeat("Original body\n", 1024)
	buildTestWrite(t, vault, options.File, original)
	index := filepath.Join(t.TempDir(), "index.sqlite")
	if _, err := Build(vault, Locations{DBPath: index}); err != nil {
		t.Fatal(err)
	}
	before := mustReadFile(t, index)

	cmd := testutil.ChildCommand(context.Background(), "-test.run=^TestSetPartialWriteKeepsOriginalAndIndex$")
	cmd.Env = append(os.Environ(), vaultEnv+"="+vault, indexEnv+"="+index)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("set child failed: %v\n%s", err, out)
	}
	if got := readVaultFile(t, vault, options.File); got != original {
		t.Fatalf("note after partial write has %d bytes, want the original %d bytes", len(got), len(original))
	}
	if !bytes.Equal(before, mustReadFile(t, index)) {
		t.Fatal("failed set changed the index")
	}
	assertPathAbsent(t, index+mutationRecordSuffix)
	entries, err := os.ReadDir(vault)
	if err != nil || len(entries) != 1 || entries[0].Name() != options.File {
		t.Fatalf("vault after failed set contains %v, read error %v", entries, err)
	}
}
