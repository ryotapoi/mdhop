package core

import (
	"fmt"
	"os"
	"sort"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/mutation"
)

// mergeMetaConfig merges proposed types into existing config.
// Existing keys are preserved (user's explicit choice). Returns merged map,
// list of added keys, and list of skipped (already existing) keys.
func mergeMetaConfig(existing, proposed map[string]MetaTypeInfo) (map[string]MetaTypeInfo, []string, []string) {
	merged := make(map[string]MetaTypeInfo, len(existing)+len(proposed))
	for k, v := range existing {
		merged[k] = v
	}

	var added, skipped []string
	for k, v := range proposed {
		if _, ok := existing[k]; ok {
			skipped = append(skipped, k)
			continue
		}
		merged[k] = v
		added = append(added, k)
	}
	sort.Strings(added)
	sort.Strings(skipped)
	return merged, added, skipped
}

type InitMetaOptions struct {
	Preset    bool
	Scan      bool
	NoComment bool
	Write     *InitMetaWriteOptions
}

// InitMetaWriteOptions holds the selected configuration's initial lstat result.
type InitMetaWriteOptions struct {
	ConfigInfo os.FileInfo
}

type InitMetaResult struct {
	TOML     string
	Added    []string
	Skipped  []string
	Inferred []InferredMeta
}

func InitMeta(vaultPath string, opts InitMetaOptions, locations ...Locations) (*InitMetaResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).InitMeta(opts)
}

// VerifyInitMetaConfig checks the loaded configuration before publishing scan output.
func (v ConfiguredVault) VerifyInitMetaConfig(write InitMetaWriteOptions) error {
	return v.snapshot.verifyUnchanged(selectedLocations(v.locations).ConfigFile(v.vaultPath), write.ConfigInfo)
}

// InitMeta uses the configuration selected for this command.
func (v ConfiguredVault) InitMeta(opts InitMetaOptions) (*InitMetaResult, error) {
	vaultPath, locations := v.vaultPath, v.locations
	if !opts.Preset && !opts.Scan {
		return nil, fmt.Errorf("at least one of --preset or --scan is required")
	}

	info, err := disk.Stat(diskPathFromOS(vaultPath))
	if err != nil {
		return nil, fmt.Errorf("vault path: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("vault path is not a directory: %s", vaultPath)
	}

	snapshot, err := v.snapshot.load(vaultPath, locations)
	if err != nil {
		return nil, err
	}
	cfg := snapshot.config

	proposed := make(map[string]MetaTypeInfo)
	var inferredMap map[string]InferredMeta

	if opts.Preset {
		for _, p := range presetMetaTypes() {
			proposed[p.Key] = p.Info
		}
	}

	if opts.Scan {
		scanned, err := scanMetaTypes(vaultPath, cfg, locations...)
		if err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		inferredMap = scanned
		// Scan results override preset (data-driven > curated)
		for key, im := range scanned {
			proposed[key] = MetaTypeInfo{Name: im.InferredType}
		}
	}

	existing := cfg.Meta.Types
	if existing == nil {
		existing = make(map[string]MetaTypeInfo)
	}
	merged, added, skipped := mergeMetaConfig(existing, proposed)

	existingData := snapshot.toml
	if opts.Write != nil {
		location := selectedLocations(locations)
		path := location.ConfigFile(vaultPath)
		if opts.Scan {
			if err := snapshot.verifyUnchanged(path, opts.Write.ConfigInfo); err != nil {
				return nil, err
			}
		} else {
			existingData, err = readConfigTOML(path, location.ConfigPath != "")
			if err != nil {
				return nil, err
			}
		}
	}

	tomlStr, err := generateMetaTOML(existingData, merged, inferredMap, opts.NoComment)
	if err != nil {
		return nil, err
	}

	var inferredList []InferredMeta
	if inferredMap != nil {
		for _, im := range inferredMap {
			inferredList = append(inferredList, im)
		}
		sort.Slice(inferredList, func(i, j int) bool {
			return inferredList[i].Key < inferredList[j].Key
		})
	}

	return &InitMetaResult{
		TOML:     tomlStr,
		Added:    added,
		Skipped:  skipped,
		Inferred: inferredList,
	}, nil
}

func WriteInitMetaConfig(v ConfiguredVault, info os.FileInfo, toml string, verify func() error) error {
	if v.snapshot == nil {
		return fmt.Errorf("load the selected configuration before writing init-meta output")
	}
	path := selectedLocations(v.locations).ConfigFile(v.vaultPath)
	return mutation.WriteInitMetaConfig(path, info, toml, verify)
}
