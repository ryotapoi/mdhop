package conventions

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type goTarget struct {
	GOOS, GOARCH, CGO_ENABLED, GOFLAGS string
}

func (target goTarget) String() string {
	return target.GOOS + "/" + target.GOARCH
}

type listedPackage struct {
	Dir, ImportPath   string
	Standard          bool
	GoFiles, CgoFiles []string
	ImportMap         map[string]string
}

func (p listedPackage) files() []string {
	return slices.Concat(p.GoFiles, p.CgoFiles)
}

func goOutput(root string, target *goTarget, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	if target != nil {
		cmd.Env = append(cmd.Environ(), "GOOS="+target.GOOS, "GOARCH="+target.GOARCH, "CGO_ENABLED="+target.CGO_ENABLED)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %w: %s", strings.Join(args, " "), err, &stderr)
	}
	return out, nil
}

func readTypedSources(root string, includeTests bool, dirs []string) ([]sourceFile, error) {
	paths, err := sourcePaths(root, includeTests, dirs)
	if err != nil {
		return nil, err
	}
	pending := make(map[string]bool, len(paths))
	for _, path := range paths {
		pending[path] = true
	}
	listArgs := []string{"list", "-deps", "-json=Dir,ImportPath,Standard,GoFiles,CgoFiles,ImportMap"}
	args := slices.Clone(listArgs)
	if includeTests {
		args = append(args, "-test")
	}
	for _, dir := range dirs {
		args = append(args, "./"+filepath.Join(dir, "..."))
	}
	out, err := goOutput(root, nil, "env", "-json", "GOOS", "GOARCH", "CGO_ENABLED", "GOFLAGS")
	if err != nil {
		return nil, err
	}
	var active goTarget
	if err := json.Unmarshal(out, &active); err != nil {
		return nil, err
	}

	files := make(map[string]sourceFile, len(paths))
	sqliteFreeLockSource := filepath.Join(root, "internal/disk/platform/index_lock_unsupported.go")
	if err := loadTargetSources(root, active, true, args, pending, files); err != nil {
		return nil, err
	}
	if len(pending) > 0 {
		targets, err := alternateTargets(root, active)
		if err != nil {
			return nil, err
		}
		for _, target := range targets {
			if len(pending) == 0 {
				break
			}
			context := build.Default
			context.GOOS, context.GOARCH, context.CgoEnabled = target.GOOS, target.GOARCH, false
			for _, path := range paths {
				if !pending[path] {
					continue
				}
				match, err := context.MatchFile(filepath.Dir(path), filepath.Base(path))
				if err != nil {
					return nil, err
				}
				if !match {
					continue
				}
				if path == sqliteFreeLockSource {
					singleFileArgs := append(slices.Clone(listArgs), path)
					if err := loadTargetSources(root, target, false, singleFileArgs, pending, files); err != nil {
						return nil, err
					}
					continue
				}
				if err := loadTargetSources(root, target, false, args, pending, files); err != nil {
					return nil, err
				}
				break
			}
		}
	}

	result := make([]sourceFile, 0, len(paths))
	for _, path := range paths {
		if pending[path] {
			return nil, fmt.Errorf("%s: no build target provided type information", path)
		}
		result = append(result, files[path])
	}
	return result, nil
}

func alternateTargets(root string, active goTarget) ([]goTarget, error) {
	out, err := goOutput(root, nil, "tool", "dist", "list")
	if err != nil {
		return nil, err
	}
	var targets []goTarget
	for _, platform := range strings.Fields(string(out)) {
		goos, goarch, _ := strings.Cut(platform, "/")
		if goos != active.GOOS || goarch != active.GOARCH || active.CGO_ENABLED != "0" {
			targets = append(targets, goTarget{goos, goarch, "0", active.GOFLAGS})
		}
	}
	targetPriority := func(target goTarget) int {
		preferredOS := target.GOOS == "linux" || target.GOOS == "darwin" || target.GOOS == "windows"
		switch {
		case preferredOS && target.GOARCH == active.GOARCH:
			return 0
		case preferredOS:
			return 1
		case target.GOARCH == active.GOARCH:
			return 2
		default:
			return 3
		}
	}
	slices.SortStableFunc(targets, func(a, b goTarget) int {
		return targetPriority(a) - targetPriority(b)
	})
	return targets, nil
}

func loadTargetSources(root string, target goTarget, active bool, args []string, pending map[string]bool, files map[string]sourceFile) error {
	out, err := goOutput(root, &target, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", target, err)
	}
	checker := sourceTypeChecker{
		fset:     token.NewFileSet(),
		sizes:    types.SizesFor("gc", target.GOARCH),
		packages: make(map[string]listedPackage),
		imported: make(map[string]*types.Package),
	}
	if target.GOOS == build.Default.GOOS && target.GOARCH == build.Default.GOARCH &&
		(target.CGO_ENABLED == "1") == build.Default.CgoEnabled && target.GOFLAGS == "" {
		checker.standard = importer.ForCompiler(checker.fset, "source", nil).(types.ImporterFrom)
	}
	decoder := json.NewDecoder(bytes.NewReader(out))
	var listed []listedPackage
	for {
		var pkg listedPackage
		if err := decoder.Decode(&pkg); err != nil {
			if err == io.EOF {
				break
			}
			return err
		}
		listed = append(listed, pkg)
		checker.packages[pkg.ImportPath] = pkg
	}
	for _, pkg := range listed {
		var wanted []string
		for _, name := range pkg.files() {
			path := filepath.Join(pkg.Dir, name)
			if pending[path] {
				wanted = append(wanted, path)
			}
		}
		if len(wanted) == 0 {
			continue
		}
		info := &types.Info{
			Defs:      make(map[*ast.Ident]types.Object),
			Implicits: make(map[ast.Node]types.Object),
			Uses:      make(map[*ast.Ident]types.Object),
			Types:     make(map[ast.Expr]types.TypeAndValue),
		}
		typed, syntax, err := checker.check(pkg, info)
		if err != nil {
			return fmt.Errorf("%s: %w", target, err)
		}
		for _, path := range wanted {
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			files[path] = sourceFile{
				path: filepath.ToSlash(relative), fset: checker.fset, ast: syntax[path],
				pkg: typed, info: info, active: active,
			}
			delete(pending, path)
		}
	}
	return nil
}

type sourceTypeChecker struct {
	fset     *token.FileSet
	sizes    types.Sizes
	packages map[string]listedPackage
	imported map[string]*types.Package
	standard types.ImporterFrom
}

func (c *sourceTypeChecker) check(pkg listedPackage, info *types.Info) (*types.Package, map[string]*ast.File, error) {
	syntax := make(map[string]*ast.File)
	var files []*ast.File
	for _, name := range pkg.files() {
		path := filepath.Join(pkg.Dir, name)
		node, err := parser.ParseFile(c.fset, path, nil, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			return nil, nil, err
		}
		syntax[path] = node
		files = append(files, node)
	}
	conf := types.Config{
		Importer:         listedImporter{c, pkg},
		IgnoreFuncBodies: info == nil,
		Sizes:            c.sizes,
	}
	path, _, _ := strings.Cut(pkg.ImportPath, " [")
	typed, err := conf.Check(path, c.fset, files, info)
	if err != nil {
		return nil, nil, err
	}
	c.imported[pkg.ImportPath] = typed
	return typed, syntax, nil
}

type listedImporter struct {
	checker *sourceTypeChecker
	from    listedPackage
}

func (i listedImporter) Import(path string) (*types.Package, error) {
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	resolved := path
	if mapped, ok := i.from.ImportMap[path]; ok {
		resolved = mapped
	}
	if pkg, ok := i.checker.imported[resolved]; ok {
		return pkg, nil
	}
	pkg, ok := i.checker.packages[resolved]
	if !ok {
		return nil, fmt.Errorf("go list did not resolve %q for %s", path, i.from.ImportPath)
	}
	if pkg.Standard && i.checker.standard != nil {
		typed, err := i.checker.standard.ImportFrom(resolved, i.from.Dir, 0)
		if err == nil {
			i.checker.imported[resolved] = typed
		}
		return typed, err
	}
	typed, _, err := i.checker.check(pkg, nil)
	return typed, err
}
