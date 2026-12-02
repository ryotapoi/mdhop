package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type buildOutput struct {
	path    string
	sidecar bool
}

func checkBuildConfigPlacement(dbPath, vaultPath string, location Locations, full bool) error {
	configPath := location.ConfigFile(vaultPath)
	if location.ConfigPath == "" {
		absolute, err := filepath.Abs(configPath)
		if err != nil {
			return err
		}
		configPath = absolute
	}
	configEntries, err := buildPathEntries(configPath)
	if err != nil {
		return err
	}
	parents, err := buildPathEntries(filepath.Dir(dbPath))
	if err != nil {
		return err
	}
	parent := parents[len(parents)-1]
	dbEntry := filepath.Join(parent, filepath.Base(dbPath))
	outputs := []buildOutput{{path: dbEntry}}
	if location.DBPath == "" {
		outputs = append(outputs, buildOutput{path: filepath.Join(parent, cacheOriginName)})
	}
	for _, suffix := range sqliteSidecarSuffixes {
		outputs = append(outputs, buildOutput{path: dbEntry + suffix, sidecar: true})
	}
	resolved, _ := filepath.EvalSymlinks(dbPath)
	if !full && resolved != "" && resolved != dbEntry {
		for _, suffix := range sqliteSidecarSuffixes {
			outputs = append(outputs, buildOutput{path: resolved + suffix, sidecar: true})
		}
	}

	for _, config := range configEntries {
		info, err := os.Lstat(config)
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
	configInfo, configErr := os.Stat(configPath)
	if configErr != nil || !configInfo.Mode().IsRegular() {
		return nil
	}
	dbInfo, dbErr := os.Stat(resolved)
	if dbErr != nil || !os.SameFile(dbInfo, configInfo) {
		return nil
	}
	journal := resolved + rollbackJournalSuffix
	needsRecovery, err := rollbackJournalHasHeader(journal)
	if err != nil {
		return err
	}
	if needsRecovery {
		return fmt.Errorf("configuration file conflicts with recovery of build output %s: %s", dbEntry, configPath)
	}
	return nil
}

func (output buildOutput) conflictsWith(config string, configInfo os.FileInfo) (bool, error) {
	if config == output.path {
		return true, nil
	}
	outputInfo, err := os.Lstat(output.path)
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

	parent, name := filepath.Dir(output.path), filepath.Base(output.path)
	configParent, configName := filepath.Dir(config), filepath.Base(config)
	if parent != configParent {
		parentInfo, parentErr := os.Stat(parent)
		otherInfo, otherErr := os.Stat(configParent)
		if parentErr != nil || otherErr != nil || !os.SameFile(parentInfo, otherInfo) {
			return false, nil
		}
	}
	if name == configName {
		return true, nil
	}
	if configInfo == nil {
		return missingBuildNamesMatch(parent, name, configName)
	}

	entries, err := os.ReadDir(parent)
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

func resolveAmbiguousBuildNames(path string, names []string) []string {
	if len(names) > 1 {
		if name := existingBuildEntryName(path); slices.Contains(names, name) {
			return []string{name}
		}
	}
	return names
}

// buildPathEntries includes links traversed to reach a path, so replacement
// of a link itself can be detected even when its target is elsewhere.
func buildPathEntries(path string) ([]string, error) {
	if !filepath.IsAbs(path) {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		path = cwd + string(os.PathSeparator) + path
	}
	volume := filepath.VolumeName(path)
	parent := volume + string(os.PathSeparator)
	rest := filepath.ToSlash(path[len(volume):])
	var links []string
	for rest != "" {
		var name string
		name, rest, _ = strings.Cut(rest, "/")
		switch name {
		case "", ".":
			continue
		case "..":
			parent = filepath.Dir(parent)
			continue
		}
		entry := filepath.Join(parent, name)
		target, err := os.Readlink(entry)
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
			parent = volume + string(os.PathSeparator)
			target = target[len(volume):]
		}
		rest = filepath.ToSlash(target) + "/" + rest
	}
	return append(links, parent), nil
}
