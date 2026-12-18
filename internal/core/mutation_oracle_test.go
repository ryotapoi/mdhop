package core

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/indexfs"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type mutationRegistration struct {
	remove, add []string
	removeTrees []string
	movePairs   []MovedFile
}

func runMutation[T any](t *testing.T, vault string, locations []Locations, operation func() (T, error), delta func(T, linkmodel.WikilinkMode) mutationRegistration) (T, error) {
	t.Helper()
	requireRejection := func(prior error) (T, error) {
		result, err := operation()
		if err == nil {
			t.Fatalf("mutation unexpectedly succeeded without an index snapshot: %v", prior)
		}
		return result, err
	}
	selected, err := resolveDBPath(vault, locations...)
	if err != nil {
		return requireRejection(err)
	}
	db, err := indexdb.OpenBuildInput(selected)
	if err != nil {
		return requireRejection(err)
	}
	mode, err := indexdb.WikilinkMode(db)
	if err != nil {
		db.Close()
		return requireRejection(err)
	}
	rows, err := db.Query("SELECT path FROM nodes WHERE exists_flag = 1 AND type IN ('note','asset')")
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	paths := make(map[vaultpath.Path]bool)
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			rows.Close()
			db.Close()
			t.Fatal(err)
		}
		paths[vaultpath.Normalize(path)] = true
	}
	err = rows.Err()
	rows.Close()
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	result, err := operation()
	if err != nil {
		return result, err
	}
	change := delta(result, mode)
	for _, pair := range change.movePairs {
		if paths[vaultpath.Normalize(pair.From)] {
			change.remove = append(change.remove, pair.From)
			change.add = append(change.add, pair.To)
		}
	}
	for _, path := range change.remove {
		delete(paths, vaultpath.Normalize(path))
	}
	for _, tree := range change.removeTrees {
		prefix := vaultpath.Normalize(tree).String()
		for path := range paths {
			if path.String() == prefix || strings.HasPrefix(path.String(), prefix+"/") {
				delete(paths, path)
			}
		}
	}
	for _, path := range change.add {
		paths[vaultpath.Normalize(path)] = true
	}
	assertMutationIndex(t, vault, selected, selectedLocations(locations), mode, paths)
	return result, nil
}

func assertMutationIndex(t *testing.T, vault string, selected disk.Path, locations Locations, mode linkmodel.WikilinkMode, expected map[vaultpath.Path]bool) {
	t.Helper()
	actual := buildSemantics(t, selected.String())
	root, err := canonicalVault(vault)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(vault, locations)
	if err != nil {
		t.Fatal(err)
	}
	inputs := &buildInputs{
		root: root, cfg: &cfg, mode: mode,
		disk:    newReadVaultDiskPathResolver(root.String()),
		files:   make(map[vaultpath.Path]fileSignature),
		omitted: "mutation oracle",
	}
	if mode.UsesNearestBasename() {
		inputs.spellings = make(map[vaultpath.Path]string)
		inputs.scanSkips = make(map[string]string)
	}
	include := func(path disk.Path, _ os.DirEntry) (bool, error) {
		rel, err := disk.Rel(root, path)
		return !expected[vaultpath.Normalize(rel)], err
	}
	notes, err := walkVaultFiles(root, linkmodel.NodeTypeNote, include, nil)
	if err != nil {
		t.Fatal(err)
	}
	assets, err := walkVaultFiles(root, linkmodel.NodeTypeAsset, include, nil)
	if err != nil {
		t.Fatal(err)
	}
	var extraNotes, extraAssets []vaultpath.Path
	for path := range expected {
		if slices.Contains(notes, path) || slices.Contains(assets, path) {
			continue
		}
		if strings.EqualFold(filepath.Ext(path.String()), ".md") {
			extraNotes = append(extraNotes, path)
		} else {
			extraAssets = append(extraAssets, path)
		}
	}
	vaultpath.Sort(extraNotes)
	vaultpath.Sort(extraAssets)
	notes = append(notes, extraNotes...)
	assets = append(assets, extraAssets...)
	inputs.notes, err = inputs.collectFileSignatures(notes, linkmodel.NodeTypeNote)
	if err != nil {
		t.Fatal(err)
	}
	inputs.assets, err = inputs.collectFileSignatures(assets, linkmodel.NodeTypeAsset)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareBuild(inputs)
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "oracle.sqlite")
	path := indexfs.FromLocation(disk.FromOS(output))
	db, err := indexdb.StageBuild(path, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Discard()
	_, err = populateFullBuild(db, prepared)
	closeErr := db.CloseDatabase()
	if err != nil || closeErr != nil {
		t.Fatalf("build mutation oracle: %v, close: %v", err, closeErr)
	}
	if err := db.Publish(path); err != nil {
		t.Fatal(err)
	}
	want := buildSemantics(t, output)
	if !slices.Equal(actual, want) {
		for i := 0; i < min(len(actual), len(want)); i++ {
			if actual[i] != want[i] {
				t.Fatalf("mutation index differs from a full build at row %d\nactual: %s\noracle: %s", i, actual[i], want[i])
			}
		}
		t.Fatalf("mutation index has %d rows, full build has %d", len(actual), len(want))
	}
}

func TestMutationIndexMatchesFullBuildOfRegisteredInputs(t *testing.T) {
	for _, mode := range []linkmodel.WikilinkMode{linkmodel.WikilinkStrict, linkmodel.WikilinkNearest} {
		t.Run(string(mode), func(t *testing.T) {
			vault := t.TempDir()
			location := Locations{DBPath: filepath.Join(t.TempDir(), "main.sqlite")}
			buildTestWrite(t, vault, "Note.md", "[local](new.png)\n")
			if _, err := BuildWithOptions(vault, BuildOptions{WikilinkMode: &mode}, nil, location); err != nil {
				t.Fatal(err)
			}
			buildTestWrite(t, vault, "new.png", "unregistered asset")
			buildTestWrite(t, vault, "new.md", "[[Note]]\n")
			if _, err := runMutation(t, vault, []Locations{location},
				func() (*AddResult, error) {
					return Add(vault, AddOptions{Files: []string{"new.md"}}, location)
				},
				func(*AddResult, linkmodel.WikilinkMode) mutationRegistration {
					return mutationRegistration{add: []string{"new.md"}}
				},
			); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(vault, "new.md")); err != nil {
				t.Fatal(err)
			}
			if _, err := runMutation(t, vault, []Locations{location},
				func() (*UpdateResult, error) {
					return Update(vault, UpdateOptions{Files: []string{"new.md"}}, location)
				},
				func(*UpdateResult, linkmodel.WikilinkMode) mutationRegistration {
					return mutationRegistration{remove: []string{"new.md"}}
				},
			); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestBuildFingerprintClassifiesConfigFields(t *testing.T) {
	type classification struct {
		included bool
		reason   string
	}
	classified := map[string]classification{
		"Build.WikilinkMode":      {false, "The resolved mode is included separately."},
		"Build.ExcludePaths":      {true, "Selects notes and assets for registration."},
		"Meta.Types":              {true, "Determines stored value types and sort keys."},
		"Meta.LinkKeys":           {true, "Adds raw frontmatter path edges."},
		"Meta.Profiles":           {false, "Profiles validate metadata without changing stored values."},
		"Exclude.Paths":           {false, "Filters query results instead of index inputs."},
		"Exclude.Tags":            {false, "Filters query results instead of index inputs."},
		"Query.Hide.Paths":        {false, "Applies to query display."},
		"Query.Hide.Tags":         {false, "Applies to query display."},
		"Query.Via.Include.Paths": {false, "Constrains query traversal."},
		"Query.Via.Include.Tags":  {false, "Constrains query traversal."},
		"Query.Via.Exclude.Paths": {false, "Constrains query traversal."},
		"Query.Via.Exclude.Tags":  {false, "Constrains query traversal."},
	}
	var visit func(string, reflect.Type)
	visit = func(prefix string, typ reflect.Type) {
		for i := range typ.NumField() {
			field := typ.Field(i)
			path := prefix + field.Name
			fieldType := field.Type
			if fieldType.Kind() == reflect.Pointer {
				fieldType = fieldType.Elem()
			}
			if fieldType.Kind() == reflect.Struct {
				visit(path+".", fieldType)
				continue
			}
			rule, ok := classified[path]
			if !ok || rule.reason == "" {
				t.Errorf("Config.%s has no fingerprint classification and reason", path)
			}
			delete(classified, path)
			base := Config{}
			changed := Config{}
			value := reflect.ValueOf(&changed).Elem()
			for _, fieldName := range strings.Split(path, ".") {
				if value.Kind() == reflect.Pointer {
					value.Set(reflect.New(value.Type().Elem()))
					value = value.Elem()
				}
				value = value.FieldByName(fieldName)
			}
			switch value.Kind() {
			case reflect.Slice:
				value.Set(reflect.MakeSlice(value.Type(), 1, 1))
			case reflect.Map:
				value.Set(reflect.MakeMap(value.Type()))
				value.SetMapIndex(reflect.ValueOf("rating"), reflect.ValueOf(MetaTypeInfo{Name: MetaTypeString}))
			case reflect.Pointer:
				value.Set(reflect.New(value.Type().Elem()))
			default:
				t.Errorf("no test value for Config.%s", path)
			}
			before, err := buildFingerprint("root", &base, linkmodel.WikilinkNearest)
			if err != nil {
				t.Fatal(err)
			}
			after, err := buildFingerprint("root", &changed, linkmodel.WikilinkNearest)
			if err != nil {
				t.Fatal(err)
			}
			if (before != after) != rule.included {
				t.Errorf("Config.%s fingerprint participation does not match its classification", path)
			}
		}
	}
	visit("", reflect.TypeFor[Config]())
	if len(classified) > 0 {
		t.Errorf("fingerprint classifications have no Config field: %v", classified)
	}
}

func runMutationAdd(t *testing.T, vault string, opts AddOptions, locations ...Locations) (*AddResult, error) {
	t.Helper()
	return runMutation(t, vault, locations, func() (*AddResult, error) { return Add(vault, opts, locations...) },
		func(_ *AddResult, mode linkmodel.WikilinkMode) mutationRegistration {
			return mutationRegistration{add: expectedMutationSpellings(t, vault, mode, opts.Files)}
		})
}

func runMutationMove(t *testing.T, vault string, opts MoveOptions, locations ...Locations) (*MoveResult, error) {
	t.Helper()
	return runMutation(t, vault, locations, func() (*MoveResult, error) { return Move(vault, opts, locations...) },
		func(_ *MoveResult, mode linkmodel.WikilinkMode) mutationRegistration {
			return mutationRegistration{remove: []string{opts.From}, add: expectedMutationSpellings(t, vault, mode, []string{opts.To})}
		})
}

func runMutationMoveDir(t *testing.T, vault string, opts MoveDirOptions, locations ...Locations) (*MoveDirResult, error) {
	t.Helper()
	return runMutation(t, vault, locations, func() (*MoveDirResult, error) { return MoveDir(vault, opts, locations...) }, movedRegistration)
}

func runMutationMoveTemplate(t *testing.T, vault string, opts MoveTemplateOptions, locations ...Locations) (*MoveDirResult, error) {
	t.Helper()
	return runMutation(t, vault, locations, func() (*MoveDirResult, error) { return MoveTemplate(vault, opts, locations...) }, movedRegistration)
}

func movedRegistration(result *MoveDirResult, _ linkmodel.WikilinkMode) mutationRegistration {
	return mutationRegistration{movePairs: result.Moved}
}

func runMutationUpdate(t *testing.T, vault string, opts UpdateOptions, locations ...Locations) (*UpdateResult, error) {
	t.Helper()
	return runMutation(t, vault, locations, func() (*UpdateResult, error) { return Update(vault, opts, locations...) },
		func(*UpdateResult, linkmodel.WikilinkMode) mutationRegistration {
			var change mutationRegistration
			diskPaths := newReadVaultDiskPathResolver(vault)
			for _, path := range opts.Files {
				full, err := diskPaths.existingPath(vaultpath.Normalize(path))
				if err == nil {
					if strings.EqualFold(filepath.Ext(path), ".md") {
						_, err = disk.Stat(full)
					} else {
						var info os.FileInfo
						info, err = statUpdateAsset(full)
						if err == nil && info == nil {
							err = os.ErrNotExist
						}
					}
				}
				if os.IsNotExist(err) {
					change.remove = append(change.remove, path)
				}
			}
			return change
		})
}

func runMutationDelete(t *testing.T, vault string, opts DeleteOptions, locations ...Locations) (*DeleteResult, error) {
	t.Helper()
	return runMutation(t, vault, locations, func() (*DeleteResult, error) { return Delete(vault, opts, locations...) },
		func(*DeleteResult, linkmodel.WikilinkMode) mutationRegistration {
			return mutationRegistration{removeTrees: opts.Files}
		})
}

func runMutationDisambiguate(t *testing.T, vault string, opts DisambiguateOptions, locations ...Locations) (*DisambiguateResult, error) {
	t.Helper()
	return runMutation(t, vault, locations, func() (*DisambiguateResult, error) { return Disambiguate(vault, opts, locations...) },
		func(*DisambiguateResult, linkmodel.WikilinkMode) mutationRegistration { return mutationRegistration{} })
}

func runMutationSet(t *testing.T, vault string, opts SetOptions, locations ...Locations) (*SetResult, error) {
	t.Helper()
	return runMutation(t, vault, locations, func() (*SetResult, error) { return Set(vault, opts, locations...) },
		func(*SetResult, linkmodel.WikilinkMode) mutationRegistration { return mutationRegistration{} })
}

func expectedMutationSpellings(t *testing.T, vault string, mode linkmodel.WikilinkMode, paths []string) []string {
	t.Helper()
	if !mode.UsesNearestBasename() {
		return paths
	}
	resolver := newReadVaultDiskPathResolver(vault)
	var observed []string
	for _, path := range paths {
		actual, err := resolver.existingPath(vaultpath.Normalize(path))
		if err != nil {
			t.Fatal(err)
		}
		relative, err := disk.Rel(disk.FromOS(vault), actual)
		if err != nil {
			t.Fatal(err)
		}
		observed = append(observed, relative)
	}
	return observed
}

func runMutationWithoutOracle[T any](t *testing.T, reason string, operation func() (T, error)) (T, error) {
	t.Helper()
	if strings.TrimSpace(reason) == "" {
		t.Fatal("mutation oracle exception requires a reason")
	}
	return operation()
}
