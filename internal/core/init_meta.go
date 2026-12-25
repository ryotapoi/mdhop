package core

import (
	"fmt"
	"os"
	"sort"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/mutation"
)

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

type InitMetaWriteOptions struct {
	ConfigInfo os.FileInfo
}

type InitMetaResult struct {
	TOML    string
	Added   []string
	Skipped []string
}

func (v ConfiguredVault) VerifyInitMetaConfig(write InitMetaWriteOptions) error {
	return v.snapshot.verifyUnchanged(v.location.ConfigFile(v.vaultPath), write.ConfigInfo)
}

func (v ConfiguredVault) InitMeta(opts InitMetaOptions) (*InitMetaResult, error) {
	vaultPath, location, snapshot := v.vaultPath, v.location, v.snapshot
	if !opts.Preset && !opts.Scan {
		return nil, fmt.Errorf("at least one of --preset or --scan is required")
	}

	info, err := disk.Stat(disk.FromOS(vaultPath))
	if err != nil {
		return nil, fmt.Errorf("vault path: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("vault path is not a directory: %s", vaultPath)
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
		scanned, err := scanMetaTypes(vaultPath, cfg, location)
		if err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		inferredMap = scanned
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

	return &InitMetaResult{
		TOML:    tomlStr,
		Added:   added,
		Skipped: skipped,
	}, nil
}

func WriteInitMetaConfig(v ConfiguredVault, info os.FileInfo, toml string, verify func() error) error {
	return mutation.WriteInitMetaConfig(v.location.ConfigFile(v.vaultPath), info, toml, verify)
}
