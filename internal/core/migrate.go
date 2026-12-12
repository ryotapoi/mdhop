package core

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
	"gopkg.in/yaml.v3"
)

const dataDirName = ".mdhop"

// Migrate converts the fixed legacy configuration and rebuilds the default index.
// Legacy resources are removed only after the completed index is published.
func Migrate(vaultPath string) (*BuildResult, error) {
	return MigrateWithRecovery(vaultPath, nil)
}

// MigrateWithRecovery reports a previous mutation before migrating and rebuilding.
func MigrateWithRecovery(vaultPath string, notify func(*InterruptedMutation)) (*BuildResult, error) {
	vault, err := canonicalVault(vaultPath)
	if err != nil {
		return nil, err
	}
	legacy, err := migrationEntry(vault, "mdhop.yaml")
	if err != nil {
		return nil, err
	}
	config, err := migrationEntry(vault, "mdhop.toml")
	if err != nil {
		return nil, err
	}
	oldDir := disk.Join(vault, dataDirName)
	location := Locations{}
	indexPath, err := indexPathForRoot(vault, location)
	if err != nil {
		return nil, err
	}
	var legacyIndexToRemove disk.Path
	writer, err := beginIndexWrite(string(vault), indexPath, IndexWritePolicy{
		recovery: &indexWriteRecovery{notify: notify},
		checkPlacement: func(files *indexFileMatcher) error {
			var err error
			legacyIndexToRemove, err = checkMigrationPlacement(files.dbPath.Disk(), legacy, config, oldDir)
			return err
		},
	}, location)
	if err != nil {
		return nil, err
	}
	defer writer.Close()
	dbp, indexFiles, record := writer.dbPath, writer.indexFiles, writer.interrupted

	var legacyMode os.FileMode
	exists := make(map[disk.Path]bool)
	for _, path := range []disk.Path{legacy, config, oldDir} {
		info, err := disk.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		exists[path] = true
		if path == legacy {
			legacyMode = info.Mode().Perm()
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("migration target is a symlink: %s", path)
		}
		if path != oldDir && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("configuration is not a regular file: %s", path)
		}
		if path == oldDir && !info.IsDir() {
			return nil, fmt.Errorf("legacy index path is not a directory: %s", path)
		}
	}
	if exists[legacy] && exists[config] {
		return nil, fmt.Errorf("both %s and %s exist; preserve or remove one before migrating", legacy, config)
	}
	legacyDB := disk.Join(oldDir, dbFileName)
	for _, path := range []disk.Path{legacyDB, dbp.Disk()} {
		if err := checkIndexBeforeRecovery(path, true); err != nil {
			return nil, fmt.Errorf("rebuild failed; legacy configuration and index retained: %w", err)
		}
	}
	created := false
	if exists[legacy] {
		data, err := disk.ReadFile(legacy)
		if err != nil {
			return nil, err
		}
		converted, err := convertLegacyConfig(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", legacy, err)
		}
		file, err := mutation.CreateMigrationConfig(config, legacyMode)
		if err != nil {
			return nil, fmt.Errorf("save %s: %w", config, err)
		}
		created = true
		// Set the final permissions before writing any configuration content.
		if err := file.Chmod(legacyMode); err != nil {
			err = errors.Join(err, file.Close())
			return nil, rollbackMigrationConfig(config, fmt.Errorf("save %s: %w", config, err))
		}
		_, writeErr := file.Write(converted)
		err = errors.Join(writeErr, file.Close())
		if err != nil {
			return nil, rollbackMigrationConfig(config, fmt.Errorf("save %s: %w", config, err))
		}
	}
	inputs, err := collectBuildInputs(vault, indexFiles, vaultpath.Normalize(disk.Base(legacy)).String(),
		buildWikilinkMode{legacy: legacyDB, full: true})
	var prepared *preparedBuild
	if err == nil {
		prepared, err = prepareBuild(inputs)
	}
	if err == nil {
		err = validateMigrationConfigGlobs(*prepared.inputs.cfg)
	}
	var result *BuildResult
	if err == nil {
		result, err = buildPrepared(dbp, prepared)
	}
	if err != nil {
		if created {
			err = rollbackMigrationConfig(config, err)
		}
		return nil, fmt.Errorf("rebuild failed; legacy configuration and index retained: %w", err)
	}
	recordErr := clearPublishedMutationRecord(dbp, record)
	if err := cleanupMigration(legacy, legacyIndexToRemove); err != nil {
		return nil, errors.Join(fmt.Errorf("index rebuilt at %s; configuration is %s; %w", dbp, config, err), recordErr)
	}
	if recordErr != nil {
		return nil, recordErr
	}
	return result, nil
}

func checkMigrationPlacement(dbp, legacy, config, oldDir disk.Path) (disk.Path, error) {
	realDB, err := migrationPhysicalPath(dbp)
	if err != nil {
		return "", err
	}
	realParent, err := migrationPhysicalPath(disk.Dir(dbp))
	if err != nil {
		return "", err
	}
	legacyIndexRoot, err := migrationPhysicalPath(oldDir)
	if err != nil {
		legacyIndexRoot = oldDir
	}
	separator := string(filepath.Separator)
	legacyIndexPrefix := strings.TrimSuffix(string(legacyIndexRoot), separator) + separator
	var legacyIndexToRemove disk.Path
	if entry, err := disk.Lstat(oldDir); err == nil && entry.IsDir() {
		legacyIndexToRemove = oldDir
	}
	// A final DB symlink can point out of the old directory while the lock remains inside.
	for _, path := range []disk.Path{realDB, realParent} {
		if path == legacy || path == config || path == legacyIndexRoot || strings.HasPrefix(string(path), legacyIndexPrefix) {
			return "", fmt.Errorf("default cache index conflicts with migration targets: %s", dbp)
		}
	}
	return legacyIndexToRemove, nil
}

func rollbackMigrationConfig(path disk.Path, cause error) error {
	if err := mutation.RemoveEntry(path); err != nil {
		return errors.Join(cause, fmt.Errorf("rollback failed; generated configuration remains at %s: %w", path, err))
	}
	return cause
}

func cleanupMigration(legacy, oldDir disk.Path) error {
	var failures []error
	if err := mutation.RemoveEntry(legacy); err != nil && !os.IsNotExist(err) {
		failures = append(failures, fmt.Errorf("cleanup failed; legacy configuration remains at %s: %w", legacy, err))
	}
	if oldDir != "" {
		if err := mutation.RemoveLegacyIndex(oldDir); err != nil {
			failures = append(failures, fmt.Errorf("cleanup failed; legacy index may remain at %s: %w", oldDir, err))
		}
	}
	return errors.Join(failures...)
}

func migrationEntry(parent disk.Path, name string) (disk.Path, error) {
	path, err := diskChildSpelling(parent, name)
	if os.IsNotExist(err) {
		return disk.Join(parent, name), nil
	}
	return path, err
}

func migrationPhysicalPath(path disk.Path) (disk.Path, error) {
	resolved, err := disk.EvalSymlinks(path)
	if err == nil {
		return diskSpelling(resolved)
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	parent := disk.Dir(path)
	if parent == path {
		return "", err
	}
	resolvedParent, err := migrationPhysicalPath(parent)
	if err != nil {
		return "", err
	}
	return disk.Join(resolvedParent, disk.Base(path)), nil
}

// convertLegacyConfig accepts only the complete supported configuration schema.
// The YAML node boundary prevents unknown fields and nonrepresentable values
// from disappearing during conversion, including mixed metadata declarations.
func convertLegacyConfig(data []byte) ([]byte, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	err := decoder.Decode(&doc)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("expected one YAML document")
	}
	var raw any = map[string]any{}
	if len(doc.Content) != 0 && !(doc.Content[0].Tag == "!!null" && doc.Content[0].Value == "") {
		raw, err = legacyConfigValue(doc.Content[0], "", 0)
		if err != nil {
			return nil, err
		}
	}
	converted, err := toml.Marshal(raw)
	if err != nil {
		return nil, err
	}
	cfg, err := decodeConfig(converted, "converted configuration")
	if err != nil {
		return nil, err
	}
	if err := validateMigrationConfigGlobs(cfg); err != nil {
		return nil, err
	}
	return converted, nil
}

// Migration validates every filter, including those unused by the rebuild.
// Metadata profile globs are already validated when the config is decoded.
func validateMigrationConfigGlobs(cfg Config) error {
	for _, patterns := range [][]string{cfg.Build.ExcludePaths, cfg.Exclude.Paths, cfg.Query.Hide.Paths, cfg.Query.Via.Include.Paths} {
		if err := validateGlobPatterns(patterns); err != nil {
			return err
		}
	}
	if cfg.Query.Via.Exclude != nil {
		if err := validateGlobPatterns(cfg.Query.Via.Exclude.Paths); err != nil {
			return err
		}
	}
	return nil
}

func legacyConfigValue(node *yaml.Node, path string, depth int) (any, error) {
	if depth > 100 {
		return nil, fmt.Errorf("%s: recursive or excessively nested YAML", path)
	}
	if node.Kind == yaml.AliasNode {
		return legacyConfigValue(node.Alias, path, depth+1)
	}
	var fields map[string]string
	shape := "map"
	switch path {
	case "":
		fields = map[string]string{"build": "build", "exclude": "exclude", "query": "query", "meta": "meta"}
	case "build":
		fields = map[string]string{"exclude_paths": "strings"}
	case "exclude", "query.hide", "query.via.include", "query.via.exclude":
		fields = map[string]string{"paths": "strings", "tags": "strings"}
	case "query":
		fields = map[string]string{"hide": "query.hide", "via": "query.via"}
	case "query.via":
		fields = map[string]string{"include": "query.via.include", "exclude": "query.via.exclude"}
	case "meta":
		fields = map[string]string{"types": "types", "profiles": "profiles", "link_keys": "strings"}
	case "profile":
		fields = map[string]string{"path": "string", "require": "strings"}
	case "type":
		if node.Kind == yaml.ScalarNode && node.Tag == "!!str" {
			return node.Value, nil
		}
		fields = map[string]string{"ordered": "strings"}
	case "types":
	case "strings", "profiles":
		shape = "array"
	case "string":
		shape = "string"
	}
	if shape == "string" {
		if node.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("%s: expected string", path)
		}
		var text string
		if err := node.Decode(&text); err != nil {
			return nil, err
		}
		return text, nil
	}
	if node.Tag == "!!null" && path != "query.via.exclude" && path != "type" {
		if shape == "array" {
			return []any{}, nil
		}
		if shape == "map" {
			return map[string]any{}, nil
		}
	}
	if shape == "array" {
		if node.Kind != yaml.SequenceNode {
			return nil, fmt.Errorf("%s: expected array", path)
		}
		values := make([]any, 0, len(node.Content))
		child := "string"
		if path == "profiles" {
			child = "profile"
		}
		for _, entry := range node.Content {
			value, err := legacyConfigValue(entry, child, depth+1)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
			values = append(values, value)
		}
		return values, nil
	}
	if node.Kind != yaml.MappingNode || node.Tag != "!!map" {
		return nil, fmt.Errorf("%s: expected mapping", path)
	}
	values := make(map[string]any)
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
			return nil, fmt.Errorf("%s: expected string key (YAML merge keys are unsupported)", path)
		}
		child, ok := fields[key.Value]
		if path == "types" {
			child, ok = "type", true
		}
		if !ok {
			return nil, diagnostic.Errorf("%s: unknown field %q", path, key.Value)
		}
		if _, exists := values[key.Value]; exists {
			return nil, diagnostic.Errorf("%s: duplicate field %q", path, key.Value)
		}
		value, err := legacyConfigValue(node.Content[i+1], child, depth+1)
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", path, key.Value, err)
		}
		values[key.Value] = value
	}
	return values, nil
}
