package core

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type preparedBuild struct {
	notes       []preparedNote
	resolveMaps *resolveMaps
	inputs      *buildInputs
}

type preparedNote struct {
	path  vaultpath.Path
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

func (inputs *buildInputs) readChangedNotes(previous map[vaultpath.Path]savedBuildFile) ([]preparedNote, error) {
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

func (inputs *buildInputs) readNote(path vaultpath.Path) (*preparedNote, error) {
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
		inputs.readSkips = make(map[vaultpath.Path]unreadableBuildNote)
	}
	inputs.readSkips[path] = unreadableBuildNote{spelling, filesystemErrorCause(denied.err).Error(), inputs.files[path]}
	delete(inputs.files, path)
	delete(inputs.spellings, path)
	return nil, nil
}

func readBuildNote(inputs *buildInputs, rel vaultpath.Path) (preparedNote, error) {
	fullPath, err := inputs.disk.existingPath(rel)
	if err != nil {
		return preparedNote{}, err
	}
	expected := inputs.files[rel]
	file, err := disk.OpenNote(fullPath)
	if err != nil {
		info, statErr := disk.Stat(fullPath)
		if statErr != nil {
			return preparedNote{}, statErr
		}
		if !info.Mode().IsRegular() || signatureOf(info) != expected {
			return preparedNote{}, buildInputChanged(rel.String())
		}
		return preparedNote{}, inputs.buildNoteReadError(fullPath, err)
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil {
		return preparedNote{}, err
	}
	if !before.Mode().IsRegular() || signatureOf(before) != expected {
		return preparedNote{}, buildInputChanged(rel.String())
	}
	content, err := io.ReadAll(file)
	if err != nil {
		return preparedNote{}, inputs.buildNoteReadError(fullPath, err)
	}
	after, err := disk.Stat(fullPath)
	if err != nil {
		return preparedNote{}, err
	}
	if !after.Mode().IsRegular() || signatureOf(after) != signatureOf(before) {
		return preparedNote{}, buildInputChanged(rel.String())
	}
	pr := parseIndexNote(rel, string(content), inputs.cfg.Meta.LinkKeys, inputs.mode)
	return preparedNote{path: rel, lines: countLines(string(content)), links: pr.Links, meta: pr.Meta}, nil
}

func (inputs *buildInputs) buildNoteReadError(path disk.Path, err error) error {
	if inputs.skipsLocalInputs() && isNoteReadDenied(err) {
		return &buildNoteReadDenied{path: path, err: err}
	}
	return err
}

func isNoteReadDenied(err error) bool {
	return errors.Is(err, os.ErrPermission)
}

func parseIndexNote(source vaultpath.Path, content string, linkKeys []string, mode linkmodel.WikilinkMode) parseResult {
	parsed := linkparse.Parse(content, linkKeys, mode)
	parsed.Links = slices.DeleteFunc(parsed.Links, func(link linkOccur) bool {
		return link.LinkType().PathChecked() && linkDestinationError(source, link) != nil
	})
	return parsed
}

func appendBuildLinkErrors(errs []error, path vaultpath.Path, links []linkOccur, rm *resolveMaps) []error {
	for _, link := range links {
		if len(errs) >= maxBuildErrors {
			break
		}
		if err := validateParsedLink(path.String(), link, rm); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

func buildInputChanged(path string) error {
	return fmt.Errorf("build input changed during build: %s; run build again", path)
}
