package core

import (
	"bytes"
	"fmt"
	"math"
	"os"

	"github.com/pelletier/go-toml/v2"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type MetaTypeName string

const (
	MetaTypeString  MetaTypeName = "string"
	MetaTypeNumber  MetaTypeName = "number"
	MetaTypeDate    MetaTypeName = "date"
	MetaTypeSemver  MetaTypeName = "semver"
	MetaTypeOrdered MetaTypeName = "ordered"
)

type MetaTypeInfo struct {
	Name          MetaTypeName
	OrderedValues []string
}

type MetaConfig struct {
	Types    map[string]MetaTypeInfo `toml:"-"`
	Profiles []MetaRequireProfile    `toml:"profiles"`
	LinkKeys []string                `toml:"link_keys"`
}

type MetaRequireProfile struct {
	Path    string   `toml:"path"`
	Require []string `toml:"require"`
}

func (mc MetaConfig) LookupType(key string) (MetaTypeInfo, bool) {
	info, ok := mc.Types[key]
	if !ok {
		return MetaTypeInfo{Name: MetaTypeString}, false
	}
	return info, true
}

type Config struct {
	Build   BuildConfig   `toml:"build"`
	Exclude ExcludeConfig `toml:"exclude"`
	Query   QueryConfig   `toml:"query"`
	Meta    MetaConfig    `toml:"meta"`
}

type BuildConfig struct {
	WikilinkMode *linkmodel.WikilinkMode `toml:"wikilink_mode"`
	ExcludePaths []string                `toml:"exclude_paths"`
}

type ExcludeConfig struct {
	Paths []string `toml:"paths"`
	Tags  []string `toml:"tags"`
}

type QueryConfig struct {
	Hide ExcludeConfig  `toml:"hide"`
	Via  QueryViaConfig `toml:"via"`
}

type QueryViaConfig struct {
	Include ExcludeConfig  `toml:"include"`
	Exclude *ExcludeConfig `toml:"exclude"`
}

func LoadConfig(vaultPath string, locations ...Locations) (Config, error) {
	snapshot, err := readConfigSnapshot(vaultPath, locations)
	return snapshot.config, err
}

type configSnapshot struct {
	config Config
	toml   []byte
}

func (s *configSnapshot) load(vaultPath string, locations []Locations) (configSnapshot, error) {
	if s != nil {
		return *s, nil
	}
	return readConfigSnapshot(vaultPath, locations)
}

func readConfigSnapshot(vaultPath string, locations []Locations) (configSnapshot, error) {
	location := selectedLocations(locations)
	path := location.ConfigFile(vaultPath)
	data, err := readConfigTOML(path, location.ConfigPath != "")
	if err != nil || data == nil {
		return configSnapshot{}, err
	}
	cfg, err := decodeConfig(data, path.String())
	if err != nil {
		return configSnapshot{}, err
	}
	return configSnapshot{config: cfg, toml: data}, nil
}

func readConfigTOML(path disk.Path, explicit bool) ([]byte, error) {
	data, err := disk.ReadFile(path)
	if os.IsNotExist(err) && !explicit {
		return nil, nil
	}
	return data, err
}

func (s configSnapshot) verifyUnchanged(path disk.Path, initial os.FileInfo) error {
	if err := verifyConfigEndpoint(path, initial); err != nil {
		return err
	}
	current, err := readConfigTOML(path, false)
	if endpointErr := verifyConfigEndpoint(path, initial); endpointErr != nil {
		return endpointErr
	}
	if err != nil {
		return err
	}
	if (s.toml == nil) != (current == nil) || !bytes.Equal(s.toml, current) {
		return configChanged(path)
	}
	return nil
}

func verifyConfigEndpoint(path disk.Path, initial os.FileInfo) error {
	current, err := disk.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("stat configuration: %w", err)
	}
	if current == nil && initial == nil {
		return nil
	}
	if current == nil || initial == nil || !os.SameFile(initial, current) ||
		current.Mode().Type() != initial.Mode().Type() || current.Mode().Perm() != initial.Mode().Perm() {
		return configChanged(path)
	}
	return nil
}

func configChanged(path disk.Path) error {
	return diagnostic.Errorf("configuration file %q changed during init-meta", path.String())
}

type ConfiguredVault struct {
	vaultPath string
	locations []Locations
	snapshot  *configSnapshot
}

func LoadVaultConfig(vaultPath string, locations Locations) (ConfiguredVault, error) {
	selected := []Locations{locations}
	snapshot, err := readConfigSnapshot(vaultPath, selected)
	if err != nil {
		return ConfiguredVault{}, err
	}
	return ConfiguredVault{vaultPath, selected, &snapshot}, nil
}

func (v ConfiguredVault) loadConfig() (Config, error) {
	snapshot, err := v.snapshot.load(v.vaultPath, v.locations)
	return snapshot.config, err
}

func decodeConfig(data []byte, p string) (Config, error) {
	var cfg Config
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("%s: %w", p, err)
	}
	if cfg.Build.WikilinkMode != nil {
		if _, err := linkmodel.ParseWikilinkMode(string(*cfg.Build.WikilinkMode)); err != nil {
			return Config{}, fmt.Errorf("%s: build.wikilink_mode: %w", p, err)
		}
	}
	var raw struct {
		Meta struct {
			Types map[string]any `toml:"types"`
		} `toml:"meta"`
	}
	if err := toml.Unmarshal(data, &raw); err != nil {
		return Config{}, fmt.Errorf("%s: %w", p, err)
	}
	if raw.Meta.Types != nil {
		cfg.Meta.Types = make(map[string]MetaTypeInfo, len(raw.Meta.Types))
		for key, value := range raw.Meta.Types {
			info, err := decodeMetaType(value)
			if err != nil {
				return Config{}, fmt.Errorf("%s: meta.types.%s: %w", p, key, err)
			}
			cfg.Meta.Types[key] = info
		}
	}
	if err := validateMetaConfig(cfg.Meta); err != nil {
		return Config{}, fmt.Errorf("%s: %w", p, err)
	}
	return cfg, nil
}

var validMetaTypeNames = map[MetaTypeName]bool{
	MetaTypeString:  true,
	MetaTypeNumber:  true,
	MetaTypeDate:    true,
	MetaTypeSemver:  true,
	MetaTypeOrdered: true,
}

const orderedRankDigits = 5

func validateMetaConfig(mc MetaConfig) error {
	maxOrderedValues := int(math.Pow10(orderedRankDigits))
	for key, info := range mc.Types {
		if !validMetaTypeNames[info.Name] {
			return diagnostic.Errorf("meta.types.%s: unknown type %q", key, info.Name)
		}
		if info.Name == MetaTypeOrdered {
			if len(info.OrderedValues) == 0 {
				return fmt.Errorf("meta.types.%s: ordered type requires non-empty value list", key)
			}
			if len(info.OrderedValues) > maxOrderedValues {
				return diagnostic.Errorf("meta.types.%s: ordered type allows at most %d values", key, maxOrderedValues)
			}
			seen := make(map[string]bool, len(info.OrderedValues))
			for _, v := range info.OrderedValues {
				if seen[v] {
					return diagnostic.Errorf("meta.types.%s: duplicate ordered value %q", key, v)
				}
				seen[v] = true
			}
		}
	}
	for _, key := range mc.LinkKeys {
		if key == "tags" {
			return diagnostic.Errorf("meta.link_keys: %q is not allowed (tags are always parsed as tag links)", key)
		}
		if key == "" {
			return fmt.Errorf("meta.link_keys: empty key is not allowed")
		}
	}
	for i, profile := range mc.Profiles {
		if len(profile.Require) == 0 {
			return fmt.Errorf("meta.profiles[%d]: require must not be empty", i)
		}
		seenKeys := make(map[string]bool, len(profile.Require))
		for _, key := range profile.Require {
			if key == "" {
				return fmt.Errorf("meta.profiles[%d].require: empty key is not allowed", i)
			}
			if seenKeys[key] {
				return diagnostic.Errorf("meta.profiles[%d].require: duplicate key %q", i, key)
			}
			seenKeys[key] = true
		}
		if profile.Path != "" {
			if err := validateGlobPatterns([]string{profile.Path}); err != nil {
				return fmt.Errorf("meta.profiles[%d].path: %w", i, err)
			}
		}
	}
	return nil
}

func filterBuildExcludes(files []vaultpath.Path, patterns []string) []vaultpath.Path {
	if len(patterns) == 0 {
		return files
	}
	result := make([]vaultpath.Path, 0, len(files))
	for _, f := range files {
		if pathMatchesFilters(f.String(), nil, patterns) {
			result = append(result, f)
		}
	}
	return result
}

func decodeMetaType(value any) (MetaTypeInfo, error) {
	if name, ok := value.(string); ok {
		return MetaTypeInfo{Name: MetaTypeName(name)}, nil
	}
	if table, ok := value.(map[string]any); ok {
		values, present := table["ordered"]
		if !present {
			return MetaTypeInfo{}, fmt.Errorf("unknown mapping keys (expected '%s')", MetaTypeOrdered)
		}
		if len(table) != 1 {
			return MetaTypeInfo{}, fmt.Errorf("unexpected extra keys alongside '%s'", MetaTypeOrdered)
		}
		array, ok := values.([]any)
		if !ok {
			return MetaTypeInfo{}, fmt.Errorf("ordered must be an array of strings")
		}
		info := MetaTypeInfo{Name: MetaTypeOrdered}
		for _, value := range array {
			text, ok := value.(string)
			if !ok {
				return MetaTypeInfo{}, fmt.Errorf("ordered must be an array of strings")
			}
			info.OrderedValues = append(info.OrderedValues, text)
		}
		return info, nil
	}
	return MetaTypeInfo{}, fmt.Errorf("expected type name or ordered table")
}
