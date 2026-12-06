package core

import (
	"errors"
	"fmt"
	"os"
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

func prepareBuild(inputs *buildInputs) (*preparedBuild, error) {
	if inputs.skipsLocalInputs() {
		notes, err := inputs.readChangedNotes(nil)
		if err != nil {
			return nil, err
		}
		return &preparedBuild{notes: notes, resolveMaps: resolveMapsForMode(inputs.notes, inputs.assets, inputs.mode, inputs.spellings), inputs: inputs}, nil
	}
	prepared := &preparedBuild{resolveMaps: resolveMapsForMode(inputs.notes, inputs.assets, inputs.mode, inputs.spellings), inputs: inputs}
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

func (inputs *buildInputs) readChangedNotes(previous map[logicalPath]savedBuildFile) ([]preparedNote, error) {
	var notes []preparedNote
	kept := inputs.notes[:0]
	for _, path := range inputs.notes {
		if saved, ok := previous[path]; !ok || saved.signature != inputs.files[path] {
			note, err := inputs.readNote(path)
			if err != nil {
				return nil, err
			}
			if note == nil {
				continue
			}
			notes = append(notes, *note)
		}
		kept = append(kept, path)
	}
	inputs.notes = kept
	return notes, nil
}

func (inputs *buildInputs) readNote(path logicalPath) (*preparedNote, error) {
	note, err := readBuildNote(inputs, path)
	if err == nil {
		return &note, nil
	}
	var denied *buildNoteReadDenied
	if !errors.As(err, &denied) {
		return nil, err
	}
	spelling, err := inputs.relativePath(denied.path)
	if err != nil {
		return nil, err
	}
	if inputs.readSkips == nil {
		inputs.readSkips = make(map[logicalPath]unreadableBuildNote)
	}
	inputs.readSkips[path] = unreadableBuildNote{spelling, filesystemErrorCause(denied.err).Error(), inputs.files[path]}
	delete(inputs.files, path)
	delete(inputs.spellings, path)
	return nil, nil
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
		if inputs.skipsLocalInputs() && errors.Is(err, os.ErrPermission) {
			return preparedNote{}, &buildNoteReadDenied{path: fullPath, err: err}
		}
		return preparedNote{}, err
	}
	after, err := disk.Stat(fullPath)
	if err != nil {
		return preparedNote{}, err
	}
	if signatureOf(after) != signatureOf(before) {
		return preparedNote{}, buildInputChanged(rel.normalized)
	}
	pr := parseIndexNote(rel, string(content), inputs.cfg.Meta.LinkKeys, inputs.mode)
	return preparedNote{path: rel, lines: countLines(string(content)), links: pr.Links, meta: pr.Meta}, nil
}

func parseIndexNote(source logicalPath, content string, linkKeys []string, mode WikilinkMode) parseResult {
	parsed := parseLinksWithLinkKeys(content, linkKeys, mode)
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
