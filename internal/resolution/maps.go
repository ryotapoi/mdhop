package resolution

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/linkparse"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type Builder struct {
	mode   linkmodel.WikilinkMode
	notes  map[vaultpath.Path]string
	assets map[vaultpath.Path]string
}

func NewBuilder(mode linkmodel.WikilinkMode) *Builder {
	return &Builder{mode: mode, notes: make(map[vaultpath.Path]string), assets: make(map[vaultpath.Path]string)}
}

func (b *Builder) AddNote(path vaultpath.Path, spelling string)  { b.notes[path] = spelling }
func (b *Builder) AddAsset(path vaultpath.Path, spelling string) { b.assets[path] = spelling }
func (b *Builder) RemoveNote(path vaultpath.Path)                { delete(b.notes, path) }
func (b *Builder) RemoveAsset(path vaultpath.Path)               { delete(b.assets, path) }

func (b *Builder) SetSpelling(path vaultpath.Path, spelling string) {
	if _, ok := b.notes[path]; ok {
		b.notes[path] = spelling
	}
	if _, ok := b.assets[path]; ok {
		b.assets[path] = spelling
	}
}

func (b *Builder) Seal() *Maps {
	source := mapSource{
		mode:       b.mode,
		notes:      make(map[vaultpath.NoteKey][]Candidate),
		assets:     make(map[vaultpath.AssetBasenameKey][]Candidate),
		notePaths:  make(pathsByKey),
		assetPaths: make(pathsByKey),
	}
	for path, spelling := range b.notes {
		key := vaultpath.NoteBasename(path)
		source.notes[key] = append(source.notes[key], makeCandidate(path, spelling))
		source.notePaths.add(path.String(), path)
		source.notePaths.add(vaultpath.TrimMarkdownExtension(path.String()), path)
	}
	for path, spelling := range b.assets {
		key := vaultpath.AssetBasename(path)
		source.assets[key] = append(source.assets[key], makeCandidate(path, spelling))
		source.assetPaths.add(path.String(), path)
	}
	return &Maps{source: source}
}

func makeCandidate(path vaultpath.Path, spelling string) Candidate {
	if spelling == "" {
		spelling = path.String()
	}
	return Candidate{Path: path, Spelling: filepath.ToSlash(spelling)}
}

type pathsByKey map[string]map[vaultpath.Path]string

func (paths pathsByKey) add(spelling string, path vaultpath.Path) {
	key := vaultpath.MatchKey(spelling)
	if paths[key] == nil {
		paths[key] = make(map[vaultpath.Path]string)
	}
	paths[key][path] = spelling
}

type mapSource struct {
	mode       linkmodel.WikilinkMode
	notes      map[vaultpath.NoteKey][]Candidate
	assets     map[vaultpath.AssetBasenameKey][]Candidate
	notePaths  pathsByKey
	assetPaths pathsByKey
}

func (s mapSource) BasenameMode() (linkmodel.WikilinkMode, error) { return s.mode, nil }
func (s mapSource) NoteBasenames(key vaultpath.NoteKey) ([]Candidate, error) {
	return s.notes[key], nil
}
func (s mapSource) AssetBasenames(key vaultpath.AssetBasenameKey) ([]Candidate, error) {
	return s.assets[key], nil
}
func (s mapSource) PathCandidates(kind linkmodel.NodeType, target string) ([]PathCandidate, error) {
	paths := s.notePaths
	if kind == linkmodel.NodeTypeAsset {
		paths = s.assetPaths
	}
	candidates := paths[vaultpath.MatchKey(target)]
	out := make([]PathCandidate, 0, len(candidates))
	for path, alias := range candidates {
		out = append(out, PathCandidate{Path: path, Alias: alias})
	}
	return out, nil
}

type Maps struct{ source mapSource }

type Validated struct{ result Result }

func (m *Maps) Validate(from vaultpath.Path, link linkparse.Link) (Validated, error) {
	result, err := Resolve(m.source, from, link)
	var ambiguous *AmbiguousBasename
	if errors.As(err, &ambiguous) {
		err = fmt.Errorf("%w: %s in %s (candidates: %s)", ErrAmbiguousLink, ambiguous.name, from, strings.Join(candidatePaths(ambiguous.candidates), ", "))
	}
	return Validated{result}, err
}

func (v Validated) Result() Result { return v.result }

func (m *Maps) LookupDestination(destination Destination) Result {
	result, _ := resolvePath(m.source, destination)
	return result
}

func (m *Maps) LookupPath(path vaultpath.Path) Result {
	result, _ := lookupPath(m.source, path)
	return result
}

func (m *Maps) LookupBasename(from vaultpath.Path, target string) (Result, error) {
	return resolveBasename(m.source, from, target, true)
}

func (m *Maps) NoteCandidates(key vaultpath.NoteKey) []string {
	return candidatePaths(m.source.notes[key])
}

func (m *Maps) AssetCandidates(key vaultpath.AssetBasenameKey) []string {
	return candidatePaths(m.source.assets[key])
}

func candidatePaths(candidates []Candidate) []string {
	result := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		result = append(result, candidate.Path.String())
	}
	slices.Sort(result)
	return result
}

type BasenameMatches struct {
	Count  int
	Unique vaultpath.Path
	Root   vaultpath.Path
}

func (m *Maps) Notes(key vaultpath.NoteKey) BasenameMatches {
	return basenameMatches(m.source.notes[key])
}

func (m *Maps) Assets(key vaultpath.AssetBasenameKey) BasenameMatches {
	return basenameMatches(m.source.assets[key])
}

func basenameMatches(candidates []Candidate) BasenameMatches {
	result := BasenameMatches{Count: len(candidates)}
	if len(candidates) == 1 {
		result.Unique = candidates[0].Path
	}
	if len(candidates) > 0 {
		winner, _, ok := selectBasename(linkmodel.WikilinkStrict, vaultpath.Path{}, candidates)
		if ok && isRoot(winner.Path) {
			result.Root = winner.Path
		}
	}
	return result
}

func CandidatePaths(notes, assets []vaultpath.Path) *MapPaths {
	builder := NewBuilder(linkmodel.WikilinkStrict)
	for _, path := range notes {
		builder.AddNote(path, "")
	}
	for _, path := range assets {
		builder.AddAsset(path, "")
	}
	sealed := builder.Seal()
	return &MapPaths{notePaths: sealed.source.notePaths, assetPaths: sealed.source.assetPaths}
}

type MapPaths struct {
	notePaths, assetPaths pathsByKey
}

func (p *MapPaths) PathCandidates(kind linkmodel.NodeType, target string) ([]PathCandidate, error) {
	return mapSource{notePaths: p.notePaths, assetPaths: p.assetPaths}.PathCandidates(kind, target)
}
