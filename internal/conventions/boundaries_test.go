package conventions

import (
	"go/ast"
	"strings"
	"testing"
)

// Rules from decisions/0032-module-and-sql-ownership.md and the disk.Path /
// logical path split.

func TestCLIDoesNotOwnIndexOrPathResolution(t *testing.T) {
	forbidden := map[string]string{
		"database/sql":       "the CLI must not query the index; add or use a core API",
		"modernc.org/sqlite": "the CLI must not open the index; add or use a core API",
		"path/filepath":      "the CLI must not resolve paths; pass them to core",
	}
	for _, file := range productionFiles(t, "cmd") {
		for path, spec := range file.imports() {
			for prefix, reason := range forbidden {
				if path == prefix || strings.HasPrefix(path, prefix+"/") {
					t.Errorf("%s imports %s: %s (ADR 0032)", file.position(spec), path, reason)
				}
			}
		}
	}
}

func TestCoreDoesNotOwnProcessOrPresentation(t *testing.T) {
	forbiddenOS := map[string]bool{"Exit": true, "Stdout": true, "Stderr": true, "Stdin": true, "Args": true}
	for _, file := range productionFiles(t, "internal") {
		if spec, ok := file.imports()["flag"]; ok {
			t.Errorf("%s imports flag: flag parsing belongs to cmd/mdhop (ADR 0032)", file.position(spec))
		}
		file.selectors("os", func(name string, node ast.Node) {
			if forbiddenOS[name] {
				t.Errorf("%s uses os.%s: process exit and terminal I/O belong to cmd/mdhop; return values or errors instead (ADR 0032)", file.position(node), name)
			}
		})
	}
}

func TestProductionCodeDoesNotUseTestutil(t *testing.T) {
	testutil := modulePath + "/internal/testutil"
	for _, file := range productionFiles(t, "cmd", "internal") {
		if strings.HasPrefix(file.path, "internal/testutil/") {
			continue
		}
		if spec, ok := file.imports()[testutil]; ok {
			t.Errorf("%s imports %s: testutil is for tests only (ADR 0032)", file.position(spec), testutil)
		}
	}
}

func TestFilesystemAccessGoesThroughDiskPaths(t *testing.T) {
	pathFunctions := map[string]bool{
		"Chmod": true, "Chtimes": true, "Create": true, "CreateTemp": true, "DirFS": true,
		"Link": true, "Lstat": true, "Mkdir": true, "MkdirAll": true, "MkdirTemp": true,
		"Open": true, "OpenFile": true, "ReadDir": true, "ReadFile": true, "Readlink": true,
		"Remove": true, "RemoveAll": true, "Rename": true, "Stat": true, "Symlink": true,
		"Truncate": true, "WriteFile": true,
	}
	for _, file := range productionFiles(t, "cmd", "internal") {
		if strings.HasPrefix(file.path, "internal/disk/") || strings.HasPrefix(file.path, "internal/testutil/") {
			continue
		}
		file.selectors("os", func(name string, node ast.Node) {
			if pathFunctions[name] {
				t.Errorf("%s calls os.%s with a string path: use the internal/disk function with a disk.Path so logical (NFC) paths cannot reach the filesystem", file.position(node), name)
			}
		})
	}
}
