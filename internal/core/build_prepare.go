package core

import (
	"fmt"
	"os"
)

type preparedBuild struct {
	notes       []preparedNote
	assets      []preparedAsset
	resolveMaps *resolveMaps
	inputs      *buildInputs
}

type preparedNote struct {
	path  string
	mtime int64
	lines int
	links []linkOccur
	meta  []FrontmatterEntry
}

type preparedAsset struct {
	path  string
	mtime int64
}

// Migration deliberately leaves reuse state invalid, since it removes an input
// after publication. The next ordinary build takes the full path.
func prepareBuildWithout(vaultPath string, indexFiles *indexFileMatcher, omittedAsset string, locations ...Locations) (*preparedBuild, error) {
	inputs, err := collectBuildInputs(vaultPath, indexFiles, omittedAsset, locations...)
	if err != nil {
		return nil, err
	}
	prepared := &preparedBuild{resolveMaps: newResolveMaps(inputs.notes, inputs.assets), inputs: inputs}
	var userErrors []error
	for _, rel := range inputs.notes {
		note, err := readBuildNote(inputs, rel)
		if err != nil {
			return nil, err
		}
		userErrors = appendBuildLinkErrors(userErrors, rel, note.links, prepared.resolveMaps)
		prepared.notes = append(prepared.notes, note)
		if len(userErrors) >= maxBuildErrors {
			break
		}
	}
	if len(userErrors) > 0 {
		return nil, formatBuildErrors(userErrors)
	}
	for _, rel := range inputs.assets {
		prepared.assets = append(prepared.assets, preparedAsset{rel, inputs.files[rel].seconds()})
	}
	return prepared, nil
}

func readBuildNote(inputs *buildInputs, rel string) (preparedNote, error) {
	fullPath, err := inputs.disk.existingPath(rel)
	if err != nil {
		return preparedNote{}, err
	}
	before, err := os.Stat(fullPath)
	if err != nil {
		return preparedNote{}, err
	}
	if signatureOf(before) != inputs.files[rel] {
		return preparedNote{}, buildInputChanged(rel)
	}
	content, err := os.ReadFile(fullPath)
	if err != nil {
		return preparedNote{}, err
	}
	after, err := os.Stat(fullPath)
	if err != nil {
		return preparedNote{}, err
	}
	if signatureOf(after) != signatureOf(before) {
		return preparedNote{}, buildInputChanged(rel)
	}
	pr := parseLinksWithLinkKeys(string(content), inputs.cfg.Meta.LinkKeys)
	return preparedNote{path: rel, mtime: before.ModTime().Unix(), lines: countLines(string(content)), links: pr.Links, meta: pr.Meta}, nil
}

// appendBuildLinkErrors validates links until the build error limit is reached.
func appendBuildLinkErrors(errs []error, path string, links []linkOccur, rm *resolveMaps) []error {
	for _, link := range links {
		if len(errs) >= maxBuildErrors {
			break
		}
		if err := validateParsedLink(path, link, rm); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

func buildInputChanged(path string) error {
	return fmt.Errorf("build input changed during build: %s; run build again", path)
}
