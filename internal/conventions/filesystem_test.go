package conventions

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const mdhopPackage = "github.com/ryotapoi/mdhop"
const diskPlatformPackage = mdhopPackage + "/internal/disk/platform"

var platformReferencesByClient = map[string][]string{
	"internal/mutation/lock.go":    {"ErrIndexLocked", "IndexLockSupported", "IndexLockOpenFlags", "LockIndexFile", "UnlockIndexFile"},
	"cmd/mdhop/mutation_output.go": {"CatchBrokenPipe"},
	"internal/core/index_lock.go": {
		"ErrIndexLocked", "IndexLockSupported", "IndexLockOpenFlags", "LockIndexFile", "UnlockIndexFile",
	},
}

func TestFilesystemBoundaries(t *testing.T) {
	for _, violation := range filesystemViolations(repositorySources(t)) {
		t.Errorf("%s: %s", violation.position, violation.message)
	}
}

func filesystemViolations(files []sourceFile) []sourceDiagnostic {
	var violations []sourceDiagnostic
	for _, file := range files {
		if strings.HasSuffix(file.path, "_test.go") || strings.HasPrefix(file.path, "internal/testutil/") {
			continue
		}
		report := func(node ast.Node, message string) {
			violations = append(violations, sourceDiagnostic{file.fset.Position(node.Pos()), message, "filesystem"})
		}
		for _, spec := range file.ast.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			if message := filesystemImportViolation(file.path, path); message != "" {
				report(spec, message)
			}
		}

		readOpens := file.filesystemCalls(report)
		ast.Inspect(file.ast, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.Ident:
				if message := file.filesystemObjectViolation(node, readOpens); message != "" {
					report(node, message)
				}
			case *ast.BasicLit:
				value := file.info.Types[node].Value
				if value != nil && value.Kind() == constant.String && constant.StringVal(value) == ".mdhop" && !file.legacyIndexSource(node) {
					report(node, "the legacy .mdhop directory belongs to migrate and build's traversal exclusion")
				}
			}
			return true
		})
	}
	return violations
}

func filesystemImportViolation(file, path string) string {
	switch path {
	case "syscall", "io/ioutil", "golang.org/x/sys/unix", "golang.org/x/sys/windows":
		if !strings.HasPrefix(file, "internal/disk/") {
			return "low-level filesystem import " + path + " belongs to internal/disk"
		}
	case diskPlatformPackage:
		if _, client := platformReferencesByClient[file]; !client && !strings.HasPrefix(file, "internal/mutation/internal/vaultfs/") {
			return "use the package that owns the platform operation"
		}
	case mdhopPackage + "/internal/mutation":
		if !slices.Contains(vaultWriteSources, file) {
			return "vault writes belong to the mutation entry points"
		}
	case mdhopPackage + "/internal/indexfs":
		if !slices.Contains(indexWriteSources, file) {
			return "index filesystem access belongs to index operations and Locations"
		}
	}
	return ""
}

var vaultWriteSources = []string{
	"internal/core/add_preview.go", "internal/core/build_incremental.go",
	"internal/core/delete.go", "internal/core/errors.go", "internal/core/frontmatter_path_guard.go", "internal/core/index_files.go",
	"internal/core/index_lock.go", "internal/core/index_mutation.go", "internal/core/init_meta.go",
	"internal/core/migrate.go", "internal/core/move_apply.go", "internal/core/move_dir.go",
	"internal/core/move_load.go", "internal/core/move_preview.go", "internal/core/move_rewrite_destination.go",
	"internal/core/move_template.go", "internal/core/move_reference.go", "internal/core/move_rewrite.go", "internal/core/mutation_plan.go", "internal/core/nearest_mutation.go",
	"internal/core/rewrite.go", "internal/core/scan_rewrite.go", "internal/core/set.go",
	"internal/core/shared_rewrite.go", "internal/core/update.go", "internal/core/util.go",
}

var indexWriteSources = []string{
	"internal/core/build.go", "internal/core/build_incremental.go",
	"internal/core/cache.go", "internal/core/index_files.go",
	"internal/core/index_lock.go", "internal/core/index_mutation.go", "internal/core/locations.go", "internal/core/mutation_plan.go",
	"internal/indexdb/build.go", "internal/indexdb/connection.go", "internal/indexdb/snapshot.go", "internal/indexdb/version.go",
	"internal/mutation/interruption.go", "internal/mutation/lock.go", "internal/mutation/plan.go", "internal/mutation/session.go",
}

func (file sourceFile) legacyIndexSource(node ast.Node) bool {
	if file.path == "internal/core/migrate.go" {
		return true
	}
	if file.path == "internal/core/build.go" {
		for _, decl := range file.ast.Decls {
			if function, ok := decl.(*ast.FuncDecl); ok && function.Name.Name == "walkVaultFiles" {
				return function.Pos() <= node.Pos() && node.End() <= function.End()
			}
		}
	}
	return false
}

func (file sourceFile) filesystemObjectViolation(node *ast.Ident, readOpens map[*ast.Ident]bool) string {
	object := file.info.Uses[node]
	if object == nil || object.Pkg() == nil {
		return ""
	}
	switch object.Pkg().Path() {
	case "os":
		return osObjectViolation(file.path, object, readOpens[node])
	case diskPlatformPackage:
		if allowed, client := platformReferencesByClient[file.path]; client && !slices.Contains(allowed, object.Name()) {
			return "platform." + object.Name() + " is outside the platform operation allowed here"
		}
	case mdhopPackage + "/internal/mutation":
		if strings.HasPrefix(file.path, "internal/mutation/") {
			return ""
		}
		symbol := object.Name()
		if receiver := methodReceiverName(object); receiver != "" {
			symbol = receiver + "." + symbol
		}
		switch symbol {
		case "TestHooks", "CleanupEmptyDirs", "CleanupDeletedDirectory", "RestoreBackupFiles", "RestoreSetBackup", "WriteRewrites", "StartMutationRecord", "RemoveMutationRecord":
			return "mutation." + symbol + " belongs to the mutation implementation"
		case "WithScan", "ScanSession.Prepare", "ScanSession.Input", "ScanSession.Rewrite", "ScanSession.Execute":
			if file.path != "internal/core/scan_rewrite.go" {
				return "mutation." + symbol + " belongs to scan_rewrite.go"
			}
		case "WithIndexMutation", "Session.Config":
			if file.path != "internal/core/index_mutation.go" {
				return "mutation." + symbol + " belongs to index_mutation.go"
			}
		case "NewPlan", "Session.Prepare", "Session.Execute":
			if file.path != "internal/core/mutation_plan.go" {
				return "mutation." + symbol + " belongs to mutation_plan.go"
			}
		case "BeginBuildWriter", "RecoveringIndexWriter.Close", "RecoveringIndexWriter.Interruption", "RecoveringIndexWriter.ClearInterruption":
			if file.path != "internal/core/build_incremental.go" {
				return "mutation." + symbol + " belongs to build_incremental.go"
			}
		case "BeginMigrateWriter", "MigrationWriter.Close", "MigrationWriter.ClearInterruption", "MigrationWriter.WriteConfig", "MigrationWriter.RollbackConfig", "MigrationWriter.CleanupLegacy":
			if file.path != "internal/core/migrate.go" {
				return "mutation." + symbol + " belongs to migrate.go"
			}
		case "PrepareDirectoryCleanup":
			if file.path != "internal/core/delete.go" {
				return "directory cleanup belongs to delete"
			}
		case "AttestLinkMeaning":
			if file.path != "internal/core/frontmatter_path_guard.go" {
				return "only the link meaning guard can attest a mutation plan"
			}
		case "WriteInitMetaConfig":
			if file.path != "internal/core/init_meta.go" {
				return "writing generated configuration belongs to init-meta"
			}
		}
	case mdhopPackage + "/internal/indexfs":
		if packageObject(object, object.Pkg().Path(), "FromLocation") && file.path != "internal/core/locations.go" && file.path != "internal/indexdb/snapshot.go" {
			return "index paths must originate in Locations"
		}
	case mdhopPackage + "/internal/core":
		if packageObject(object, object.Pkg().Path(), "dataDirName") && !file.legacyIndexSource(node) {
			return "dataDirName belongs to migrate and build's traversal exclusion"
		}
	}
	return ""
}

func (file sourceFile) filesystemCalls(report func(ast.Node, string)) map[*ast.Ident]bool {
	result := make(map[*ast.Ident]bool)
	ast.Inspect(file.ast, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		function := ast.Unparen(call.Fun)
		if file.info.Types[function].IsType() && isDiskPath(file.info.TypeOf(function)) &&
			!strings.HasPrefix(file.path, "internal/disk/") && !strings.HasPrefix(file.path, "internal/vaultpath/") &&
			file.path != "internal/core/locations.go" && file.path != "internal/indexdb/snapshot.go" {
			report(call, "disk.Path conversions belong to disk, vaultpath, or Locations")
		}
		if file.path != "internal/disk/reader.go" || !packageObject(file.object(function), "os", "OpenFile") {
			return true
		}
		flags, ok := ast.Unparen(call.Args[1]).(*ast.BinaryExpr)
		if ok && flags.Op == token.OR && packageObject(file.object(flags.X), "os", "O_RDONLY") &&
			packageObject(file.object(flags.Y), mdhopPackage+"/internal/disk", "noteNonblock") {
			result[selectorIdentifier(function)] = true
		}
		return true
	})
	return result
}

func selectorIdentifier(expr ast.Expr) *ast.Ident {
	switch expr := expr.(type) {
	case *ast.Ident:
		return expr
	case *ast.SelectorExpr:
		return expr.Sel
	default:
		return nil
	}
}

func isDiskPath(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == mdhopPackage+"/internal/disk" && named.Obj().Name() == "Path"
}

func osObjectViolation(file string, object types.Object, readOnlyOpen bool) string {
	name := object.Name()
	if name == "UserCacheDir" {
		return "use core.DefaultCacheDir for the XDG cache location on every OS"
	}
	if _, ok := object.(*types.Var); ok && packageObject(object, "os", name) && !strings.HasPrefix(file, "cmd/mdhop/") {
		if slices.Contains([]string{"Stdin", "Stdout", "Stderr", "Args"}, name) {
			return "os." + name + " belongs to cmd/mdhop"
		}
	}
	function, ok := object.(*types.Func)
	if !ok {
		return ""
	}
	if receiver := function.Signature().Recv(); receiver != nil {
		if pointer, ok := types.Unalias(receiver.Type()).(*types.Pointer); ok {
			if named, ok := types.Unalias(pointer.Elem()).(*types.Named); ok && named.Obj().Name() == "File" {
				if !osFileMethodAllowed(file, name) {
					return "os.File." + name + " is outside the filesystem operation that owns it"
				}
			}
		}
		return ""
	}
	if slices.Contains([]string{"Getenv", "Getwd", "IsExist", "IsNotExist", "IsPermission", "SameFile", "TempDir", "UserHomeDir"}, name) ||
		file == "cmd/mdhop/main.go" && name == "Exit" {
		return ""
	}
	if strings.HasPrefix(file, "internal/disk/") &&
		(slices.Contains([]string{"IsPathSeparator", "Lstat", "Open", "ReadDir", "ReadFile", "Readlink", "Stat"}, name) || readOnlyOpen) {
		return ""
	}
	if (file == "internal/indexfs/path.go" || file == "internal/mutation/internal/vaultfs/write.go") &&
		slices.Contains([]string{"Chmod", "Chtimes", "CreateTemp", "Mkdir", "MkdirAll", "MkdirTemp", "OpenFile", "Remove", "RemoveAll", "Rename", "WriteFile"}, name) {
		return ""
	}
	if file == "internal/disk/platform/set_acl_darwin.go" && name == "OpenFile" {
		return ""
	}
	return "os." + name + " is outside its allowed filesystem boundary"
}

func osFileMethodAllowed(file, method string) bool {
	if slices.Contains([]string{"Close", "Name", "Stat"}, method) {
		return true
	}
	if file == "internal/disk/reader.go" {
		return slices.Contains([]string{"Read", "ReadAt", "Seek"}, method)
	}
	if file == "internal/mutation/internal/vaultfs/writer.go" {
		return slices.Contains([]string{"Chmod", "Write", "WriteString"}, method)
	}
	if file == "internal/core/cache.go" {
		return method == "Write"
	}
	if strings.HasPrefix(file, "internal/disk/") {
		return method == "Fd" || file == "internal/disk/platform/set_ownership_unix.go" && method == "Chown"
	}
	return false
}

func TestFilesystemBoundariesForFixtures(t *testing.T) {
	fixture := violationFixtureRoot(t, "filesystem")
	want := map[lintLocation]string{
		{"cmd/mdhop/mutation_output.go", 9, "filesystem"}:  "platform.RenameNoReplace is outside",
		{"cmd/mdhop/mutation_output.go", 11, "filesystem"}: "platform.RemoveEmptyDir is outside",
		{"cmd/mdhop/mutation_output.go", 13, "filesystem"}: "platform.IndexLockSupported is outside",
		{"internal/core/index_lock.go", 17, "filesystem"}:  "platform.RemoveEmptyDir is outside",
		{"internal/core/index_lock.go", 18, "filesystem"}:  "platform.RenameNoReplace is outside",
		{"internal/core/index_lock.go", 19, "filesystem"}:  "platform.CatchBrokenPipe is outside",
		{"internal/mutation/files.go", 3, "filesystem"}:    "use the package that owns the platform operation",
		{"internal/core/build.go", 8, "filesystem"}:        "dataDirName belongs to migrate",
		{"internal/core/index_files.go", 5, "filesystem"}:  "index paths must originate in Locations",
		{"internal/core/status.go", 3, "filesystem"}:       "dataDirName belongs to migrate",
		{"internal/disk/reader.go", 12, "filesystem"}:      "os.OpenFile is outside",
		{"internal/read/dot_windows.go", 6, "filesystem"}:  "os.Remove is outside",
		{"internal/read/files.go", 4, "filesystem"}:        "low-level filesystem import io/ioutil belongs",
		{"internal/read/files.go", 6, "filesystem"}:        "low-level filesystem import syscall belongs",
		{"internal/read/files.go", 9, "filesystem"}:        "vault writes belong",
		{"internal/read/files.go", 14, "filesystem"}:       "legacy .mdhop directory belongs",
		{"internal/read/files.go", 18, "filesystem"}:       "os.Remove is outside",
		{"internal/read/files.go", 20, "filesystem"}:       "os.WriteFile is outside",
		{"internal/read/files.go", 21, "filesystem"}:       "os.File.Write is outside",
		{"internal/read/files.go", 22, "filesystem"}:       "os.File.WriteAt is outside",
		{"internal/read/files.go", 24, "filesystem"}:       "os.OpenRoot is outside",
		{"internal/read/files.go", 25, "filesystem"}:       "use core.DefaultCacheDir",
		{"internal/read/files.go", 26, "filesystem"}:       "disk.Path conversions belong",
		{"internal/read/files.go", 27, "filesystem"}:       "disk.Path conversions belong",
		{"internal/read/files.go", 28, "filesystem"}:       "os.Stdout belongs to cmd",
	}
	expectSourceDiagnostics(t, fixture, want, filesystemViolations(typedSources(t, fixture, false, "cmd", "internal")))
}
