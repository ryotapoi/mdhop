package core

import (
	"fmt"
	"slices"

	"github.com/ryotapoi/mdhop/internal/disk"
)

type preparedBuild struct {
	notes       []preparedNote
	resolveMaps *resolveMaps
	inputs      *buildInputs
}

type preparedNote struct {
	path  logicalPath
	lines int
	links []linkOccur
	meta  []FrontmatterEntry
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
	return prepared, nil
}

func readBuildNote(inputs *buildInputs, rel logicalPath) (preparedNote, error) {
	fullPath, err := inputs.disk.existingPath(rel)
	if err != nil {
		return preparedNote{}, err
	}
	before, err := disk.Stat(fullPath)
	if err != nil {
		return preparedNote{}, err
	}
	if signatureOf(before) != inputs.files[rel] {
		return preparedNote{}, buildInputChanged(rel.normalized)
	}
	content, err := disk.ReadFile(fullPath)
	if err != nil {
		return preparedNote{}, err
	}
	after, err := disk.Stat(fullPath)
	if err != nil {
		return preparedNote{}, err
	}
	if signatureOf(after) != signatureOf(before) {
		return preparedNote{}, buildInputChanged(rel.normalized)
	}
	pr := parseIndexNote(rel, string(content), inputs.cfg.Meta.LinkKeys)
	return preparedNote{path: rel, lines: countLines(string(content)), links: pr.Links, meta: pr.Meta}, nil
}

func parseIndexNote(source logicalPath, content string, linkKeys []string) parseResult {
	parsed := parseLinksWithLinkKeys(content, linkKeys)
	parsed.Links = slices.DeleteFunc(parsed.Links, func(link linkOccur) bool {
		return isPathLinkType(link.linkType) && isLinkEscaping(source.normalized, link)
	})
	return parsed
}

// appendBuildLinkErrors validates links until the build error limit is reached.
func appendBuildLinkErrors(errs []error, path logicalPath, links []linkOccur, rm *resolveMaps) []error {
	for _, link := range links {
		if len(errs) >= maxBuildErrors {
			break
		}
		if err := validateParsedLink(path.normalized, link, rm); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

func buildInputChanged(path string) error {
	return fmt.Errorf("build input changed during build: %s; run build again", path)
}
