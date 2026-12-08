package main

import (
	"crypto/rand"
	"flag"
	"fmt"
	"os"

	"github.com/ryotapoi/mdhop/internal/core"
	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/disk"
)

const initMetaHelp = `Usage: mdhop init-meta (--preset|--scan) [--write] [--no-comment] [--vault <path>] [--db <path>] [--config <path>]

Generate mdhop.toml meta type definitions from presets, a vault scan, or both.

Options:
  --db <path>      Index DB path. Default: <cache>/mdhop/vaults/<vault-hash>/index.sqlite.
  --config <path>  Read only this config file. Default: <vault>/mdhop.toml; missing default allowed.
  --preset        Required unless --scan is set. Include recommended preset type definitions.
  --scan          Required unless --preset is set. Infer type definitions from vault frontmatter.
  --write         Optional. Write to the selected configuration file instead of stdout.
  --no-comment    Optional. Omit explanatory comments from generated TOML.
  --vault <path>  Optional. Vault root directory. Default: ".".

Output:
  TOML is written to stdout by default. With --write, update --config when specified,
  otherwise <vault>/mdhop.toml. An explicit --config file must already exist;
  a missing explicit file is an error. A missing default file may be created.
  With --write, a configuration file that is a symlink is rejected. Use --config
  to specify its target directly. With --scan --write, a change to the selected
  configuration detected before publication is reported as a conflict.
  Existing settings and explicit type definitions take precedence. Updating an
  existing file preserves its permissions, but not all formatting or comments.

No index DB is opened. Note frontmatter remains YAML; generated config is TOML.

Location paths may be absolute or relative to the current directory.
Note paths and configuration globs remain relative to the vault.

Examples:
  mdhop init-meta --preset --scan
  mdhop init-meta --preset --scan --write
  mdhop init-meta --scan --no-comment

`

func runInitMeta(args []string) error {
	fs := flag.NewFlagSet("init-meta", flag.ContinueOnError)
	fs.Usage = commandUsage(fs, initMetaHelp)
	vault := fs.String("vault", ".", "vault root directory")
	db := fs.String("db", "", "index database path (relative to current directory)")
	config := fs.String("config", "", "configuration file path (relative to current directory)")
	preset := fs.Bool("preset", false, "include recommended type definitions")
	scan := fs.Bool("scan", false, "scan vault and infer types from frontmatter")
	write := fs.Bool("write", false, "write to the selected configuration file (default: stdout)")
	noComment := fs.Bool("no-comment", false, "omit comments from output")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	locations := core.Locations{DBPath: *db, ConfigPath: *config}
	configPath := locations.ConfigFile(*vault)
	var writeOptions *core.InitMetaWriteOptions
	if *write {
		configInfo, err := disk.Lstat(configPath)
		if err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("stat configuration: %w", err)
		}
		if configInfo != nil && configInfo.Mode()&os.ModeSymlink != 0 {
			return diagnostic.Errorf("configuration file %q is a symlink. Use --config to specify its target directly", configPath)
		}
		writeOptions = &core.InitMetaWriteOptions{ConfigInfo: configInfo}
	}
	configured, err := core.LoadVaultConfig(*vault, locations)
	if err != nil {
		return err
	}

	result, err := configured.InitMeta(core.InitMetaOptions{
		Preset:    *preset,
		Scan:      *scan,
		NoComment: *noComment,
		Write:     writeOptions,
	})
	if err != nil {
		return err
	}

	if writeOptions != nil {
		var verify func() error
		if *scan {
			verify = func() error { return configured.VerifyInitMetaConfig(*writeOptions) }
		}
		if err := writeInitMetaConfig(configPath, writeOptions.ConfigInfo, result.TOML, verify); err != nil {
			return err
		}
		if len(result.Added) > 0 {
			fmt.Fprintf(os.Stderr, "added %d type(s) to %s\n", len(result.Added), escapeText(string(configPath)))
		}
		if len(result.Skipped) > 0 {
			fmt.Fprintf(os.Stderr, "skipped %d existing type(s)\n", len(result.Skipped))
		}
	} else {
		_, err := fmt.Print(result.TOML)
		return err
	}

	return nil
}

func writeInitMetaConfig(configPath disk.Path, configInfo os.FileInfo, toml string, verify func() error) error {
	mode := os.FileMode(0644)
	if configInfo != nil {
		mode = configInfo.Mode().Perm()
	}
	tmpPath := configPath + disk.Path(".tmp-"+rand.Text())
	tmp, err := disk.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	defer disk.Remove(tmpPath)
	if configInfo != nil {
		// Restore existing permissions independently of the current umask.
		if err := tmp.Chmod(mode); err != nil {
			tmp.Close()
			return fmt.Errorf("set temp file permissions: %w", err)
		}
	}
	if _, err := tmp.WriteString(toml); err != nil {
		tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if verify != nil {
		if err := verify(); err != nil {
			return err
		}
	}
	if err := disk.Rename(tmpPath, configPath); err != nil {
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}
