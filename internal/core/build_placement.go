package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
)

type buildOutput struct {
	path    disk.Path
	sidecar bool
}

func checkBuildConfigPlacement(dbPath disk.Path, vaultPath string, root disk.Path, location Locations, full bool) error {
	configPath := location.ConfigFile(string(root))
	configEntries, err := buildPathEntries(configPath)
	if err != nil {
		return err
	}
	if location.ConfigPath == "" {
		absolute, err := disk.Abs(diskPathFromOS(vaultPath))
		if err != nil {
			return err
		}
		if absolute != root {
			entries, err := buildPathEntries(absolute)
			if err != nil {
				return err
			}
			// Preserve the symlinks used to reach a default configuration.
			configEntries = append(configEntries, entries[:len(entries)-1]...)
		}
	}
	parents, err := buildPathEntries(disk.Dir(dbPath))
	if err != nil {
		return err
	}
	parent := parents[len(parents)-1]
	dbEntry := disk.Join(parent, disk.Base(dbPath))
	outputs := []buildOutput{{path: dbEntry}}
	if location.DBPath == "" {
		outputs = append(outputs, buildOutput{path: disk.Join(parent, cacheOriginName)})
	}
	for _, suffix := range sqliteSidecarSuffixes {
		outputs = append(outputs, buildOutput{path: disk.Append(dbEntry, suffix), sidecar: true})
	}
	resolved, _ := disk.EvalSymlinks(dbPath)
	if !full && resolved != "" && resolved != dbEntry {
		for _, suffix := range sqliteSidecarSuffixes {
			outputs = append(outputs, buildOutput{path: disk.Append(resolved, suffix), sidecar: true})
		}
	}

	for _, config := range configEntries {
		info, err := disk.Lstat(config)
		if err != nil && !os.IsNotExist(err) {
			continue
		}
		for _, output := range outputs {
			conflict, err := output.conflictsWith(config, info)
			if err != nil {
				return err
			}
			if conflict {
				return fmt.Errorf("configuration file conflicts with build output %s: %s", output.path, configPath)
			}
		}
	}
	if resolved == "" || (full && resolved != dbEntry) {
		return nil
	}
	configInfo, configErr := disk.Stat(configPath)
	if configErr != nil || !configInfo.Mode().IsRegular() {
		return nil
	}
	dbInfo, dbErr := disk.Stat(resolved)
	if dbErr != nil || !os.SameFile(dbInfo, configInfo) {
		return nil
	}
	journal := resolved + rollbackJournalSuffix
	needsRecovery, err := indexdb.RollbackJournalHasHeader(journal)
	if err != nil {
		return err
	}
	if needsRecovery {
		return fmt.Errorf("configuration file conflicts with recovery of build output %s: %s", dbEntry, configPath)
	}
	return nil
}

func (output buildOutput) conflictsWith(config disk.Path, configInfo os.FileInfo) (bool, error) {
	if config == output.path {
		return true, nil
	}
	outputInfo, err := disk.Lstat(output.path)
	if err != nil && !os.IsNotExist(err) {
		return false, nil
	}
	if (configInfo == nil) != (outputInfo == nil) {
		return false, nil
	}
	if configInfo != nil {
		if !os.SameFile(configInfo, outputInfo) {
			return false, nil
		}
		if output.sidecar && outputInfo.Mode().IsRegular() {
			return true, nil
		}
	}

	parent, name := disk.Dir(output.path), disk.Base(output.path)
	configParent, configName := disk.Dir(config), disk.Base(config)
	if parent != configParent {
		parentInfo, parentErr := disk.Stat(parent)
		otherInfo, otherErr := disk.Stat(configParent)
		if parentErr != nil || otherErr != nil || !os.SameFile(parentInfo, otherInfo) {
			return false, nil
		}
	}
	if name == configName {
		return true, nil
	}
	if configInfo == nil {
		return disk.MissingNamesMatch(parent, name, configName)
	}

	entries, err := disk.ReadDir(parent)
	if errors.Is(err, os.ErrPermission) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	directory := directoryEntries{parent: parent, entries: entries}
	names, err := directory.names(name)
	if err != nil {
		return false, err
	}
	configNames, err := directory.names(configName)
	if err != nil {
		return false, err
	}
	if outputInfo.Mode().IsRegular() {
		names = resolveAmbiguousBuildNames(output.path, names)
		configNames = resolveAmbiguousBuildNames(config, configNames)
	}
	for _, name := range names {
		if slices.Contains(configNames, name) {
			return true, nil
		}
	}
	return false, nil
}

func resolveAmbiguousBuildNames(path disk.Path, names []string) []string {
	if len(names) > 1 {
		if name := disk.ExistingEntryName(path); slices.Contains(names, name) {
			return []string{name}
		}
	}
	return names
}

// buildPathEntries includes links traversed to reach a path, so replacement
// of a link itself can be detected even when its target is elsewhere.
func buildPathEntries(path disk.Path) ([]disk.Path, error) {
	if !filepath.IsAbs(string(path)) {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		path = diskPathFromOS(cwd+string(os.PathSeparator)) + path
	}
	volume := filepath.VolumeName(string(path))
	parent := diskPathFromOS(volume + string(os.PathSeparator))
	rest := filepath.ToSlash(string(path[len(volume):]))
	var links []disk.Path
	for rest != "" {
		var name string
		name, rest, _ = strings.Cut(rest, "/")
		switch name {
		case "", ".":
			continue
		case "..":
			parent = disk.Dir(parent)
			continue
		}
		entry := disk.Join(parent, name)
		target, err := disk.Readlink(entry)
		if err != nil {
			parent = entry
			continue
		}
		links = append(links, entry)
		if len(links) == 255 {
			return links, nil
		}
		if filepath.IsAbs(target) {
			volume := filepath.VolumeName(target)
			parent = diskPathFromOS(volume + string(os.PathSeparator))
			target = target[len(volume):]
		}
		rest = filepath.ToSlash(target) + "/" + rest
	}
	return append(links, parent), nil
}
