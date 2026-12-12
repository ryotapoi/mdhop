package resolution

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/linkparse"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

var (
	ErrAmbiguousLink    = errors.New("ambiguous link")
	ErrLinkEscapesVault = errors.New("link escapes vault")
)

type Candidate struct {
	Path     vaultpath.Path
	Spelling string
	ID       int64
}

type PathCandidate struct {
	Path  vaultpath.Path
	Alias string
}

type CandidateSource interface {
	BasenameMode() (linkmodel.WikilinkMode, error)
	NoteBasenames(vaultpath.NoteKey) ([]Candidate, error)
	AssetBasenames(vaultpath.AssetBasenameKey) ([]Candidate, error)
	PathCandidates(linkmodel.NodeType, string) ([]PathCandidate, error)
}

type Result struct {
	Type        linkmodel.NodeType
	Path        vaultpath.Path
	ID          int64
	Name        string
	Subpath     string
	Destination Destination
	Rule        BasenameRule
}

type lookupKind uint8

const (
	lookupSelf lookupKind = iota
	lookupTag
	lookupBasenameKind
	lookupPathKind
)

func classify(from vaultpath.Path, link linkparse.Link) (lookupKind, error) {
	switch {
	case link.IsSelfLink():
		return lookupSelf, nil
	case link.LinkType().IsTag():
		return lookupTag, nil
	case linkEscapes(from, link):
		return 0, linkEscapeError(from, link)
	case link.LinkType().UsesWikiBasename() && link.IsBasename() && !link.IsRelative() && !strings.HasPrefix(link.Target(), "/"):
		return lookupBasenameKind, nil
	default:
		return lookupPathKind, nil
	}
}

func Resolve(src CandidateSource, from vaultpath.Path, link linkparse.Link) (Result, error) {
	kind, err := classify(from, link)
	if err != nil {
		return Result{}, err
	}
	switch kind {
	case lookupSelf:
		return Result{Type: linkmodel.NodeTypeNote, Path: from, Subpath: link.Subpath()}, nil
	case lookupTag:
		return Result{Type: linkmodel.NodeTypeTag, Name: link.Target()}, nil
	case lookupBasenameKind:
		result, err := resolveBasename(src, from, link.Target(), true)
		result.Subpath = link.Subpath()
		return result, err
	default:
		destination := linkDestination(from, link)
		result, err := resolvePath(src, destination)
		result.Destination = destination
		result.Subpath = link.Subpath()
		return result, err
	}
}

func Dependency(from vaultpath.Path, link linkparse.Link) (string, error) {
	kind, err := classify(from, link)
	if err != nil {
		return "", err
	}
	switch kind {
	case lookupSelf, lookupTag:
		return "", nil
	case lookupBasenameKind:
		return "basename:" + vaultpath.MatchKey(link.Target()), nil
	default:
		path := linkDestination(from, link)
		if path.SelfFallback != (vaultpath.Path{}) {
			return "markdown-self:" + path.ExplicitNote.String(), nil
		}
		if link.LinkType().UsesMarkdownDestination() {
			return "markdown:" + link.Target(), nil
		}
		return "path:" + path.Fallback.String(), nil
	}
}

func ResolveName(src CandidateSource, target string) (Result, error) {
	return resolveBasename(src, vaultpath.Path{}, target, false)
}

func LookupBasename(src CandidateSource, from vaultpath.Path, target string) (Result, error) {
	return resolveBasename(src, from, target, true)
}

func resolveBasename(src CandidateSource, from vaultpath.Path, target string, contextual bool) (Result, error) {
	mode, err := src.BasenameMode()
	if err != nil {
		return Result{}, err
	}
	notes, err := src.NoteBasenames(vaultpath.MatchNoteBasename(target))
	if err != nil {
		return Result{}, err
	}
	if len(notes) > 0 {
		return resolveBasenameCandidates(mode, from, target, linkmodel.NodeTypeNote, notes, contextual)
	}
	assets, err := src.AssetBasenames(vaultpath.MatchAssetBasename(target))
	if err != nil {
		return Result{}, err
	}
	if len(assets) > 0 {
		return resolveBasenameCandidates(mode, from, target, linkmodel.NodeTypeAsset, assets, contextual)
	}
	return Result{Type: linkmodel.NodeTypePhantom, Name: target}, nil
}

type AmbiguousBasename struct {
	name       string
	kind       linkmodel.NodeType
	candidates []Candidate
}

func (e *AmbiguousBasename) Error() string {
	return fmt.Sprintf("%s: %s resolves to %d %ss", ErrAmbiguousLink, e.name, len(e.candidates), e.kind)
}
func (e *AmbiguousBasename) Paths() []string          { return candidatePaths(e.candidates) }
func (e *AmbiguousBasename) Count() int               { return len(e.candidates) }
func (e *AmbiguousBasename) Type() linkmodel.NodeType { return e.kind }
func (e *AmbiguousBasename) Unwrap() error            { return ErrAmbiguousLink }

func resolveBasenameCandidates(mode linkmodel.WikilinkMode, from vaultpath.Path, target string, kind linkmodel.NodeType, candidates []Candidate, contextual bool) (Result, error) {
	if !contextual && mode.UsesNearestBasename() && len(candidates) > 1 {
		return Result{}, &AmbiguousBasename{target, kind, candidates}
	}
	candidate, rule, ok := selectBasename(mode, from, candidates)
	if !ok {
		return Result{}, &AmbiguousBasename{target, kind, candidates}
	}
	return Result{Type: kind, Path: candidate.Path, ID: candidate.ID, Rule: rule}, nil
}

type BasenameRule string

const (
	rootPriority    BasenameRule = "root"
	nearestBasename BasenameRule = "nearest"
)

func selectBasename(mode linkmodel.WikilinkMode, from vaultpath.Path, candidates []Candidate) (Candidate, BasenameRule, bool) {
	if mode.UsesNearestBasename() {
		winner, ok := pickNearestBasename(from, candidates, func(c Candidate) string { return c.Spelling })
		return winner, nearestBasename, ok
	}
	if len(candidates) == 1 {
		return candidates[0], "", true
	}
	var root Candidate
	for _, candidate := range candidates {
		if isRoot(candidate.Path) && candidate.Path.String() > root.Path.String() {
			root = candidate
		}
	}
	return root, rootPriority, root.Path != (vaultpath.Path{})
}

func isRoot(path vaultpath.Path) bool {
	return !strings.Contains(path.String(), "/")
}

type Destination struct {
	ExplicitNote vaultpath.Path
	Fallback     vaultpath.Path
	SelfFallback vaultpath.Path
}

func (d Destination) PhantomName() string {
	return vaultpath.TrimMarkdownExtension(filepath.Base(d.Fallback.String()))
}

func LinkDestination(from vaultpath.Path, link linkparse.Link) (Destination, error) {
	if linkEscapes(from, link) {
		return Destination{}, linkEscapeError(from, link)
	}
	return linkDestination(from, link), nil
}

func linkEscapeError(from vaultpath.Path, link linkparse.Link) error {
	return fmt.Errorf("%w: %s in %s", ErrLinkEscapesVault, link.RawLink(), from)
}

func linkDestination(from vaultpath.Path, link linkparse.Link) Destination {
	if !link.LinkType().UsesMarkdownDestination() {
		return Destination{Fallback: VaultRelative(from.String(), link.Target(), link.IsRelative())}
	}
	if link.Subpath() != "" && strings.EqualFold(link.Target(), ".md") {
		return Destination{ExplicitNote: VaultRelative(from.String(), link.Target(), link.IsRelative()), SelfFallback: from}
	}
	return MarkdownDestination(from, link.Target())
}

func MarkdownDestination(from vaultpath.Path, target string) Destination {
	relative := linkparse.MarkdownTargetIsRelative(target)
	explicit := VaultRelative(from.String(), target, relative)
	fallback := explicit
	trimmed := vaultpath.TrimMarkdownExtension(target)
	if !targetEscapes(from.String(), trimmed, relative) {
		fallback = VaultRelative(from.String(), trimmed, relative)
	}
	return Destination{ExplicitNote: explicit, Fallback: fallback}
}

func VaultRelative(from, target string, relative bool) vaultpath.Path {
	if relative {
		return vaultpath.Normalize(filepath.Join(filepath.Dir(from), target))
	}
	return vaultpath.Normalize(strings.TrimPrefix(target, "/"))
}

func VaultDestination(target string) (vaultpath.Path, error) {
	return validatedPath("", target, false)
}

func SourceRelativeDestination(from, target string) (vaultpath.Path, error) {
	return validatedPath(from, target, true)
}

func MetadataDirectory(from, target string) (vaultpath.Path, error) {
	return validatedPath(from, target, linkparse.IsRelativePath(target))
}

func validatedPath(from, target string, relative bool) (vaultpath.Path, error) {
	if targetEscapes(from, target, relative) {
		return vaultpath.Path{}, fmt.Errorf("%w: %s", ErrLinkEscapesVault, target)
	}
	return VaultRelative(from, target, relative), nil
}

func linkEscapes(from vaultpath.Path, link linkparse.Link) bool {
	if link.IsBasename() && !link.IsRelative() {
		return false
	}
	return targetEscapes(from.String(), link.Target(), link.IsRelative())
}

func targetEscapes(from, target string, relative bool) bool {
	if relative {
		target = filepath.Clean(filepath.Join(filepath.Dir(from), target))
	} else {
		target = vaultpath.Normalize(strings.TrimPrefix(target, "/")).String()
	}
	return target == ".." || strings.HasPrefix(target, "../")
}

func resolvePath(src CandidateSource, dest Destination) (Result, error) {
	var explicit []PathCandidate
	if dest.ExplicitNote != (vaultpath.Path{}) {
		var err error
		explicit, err = src.PathCandidates(linkmodel.NodeTypeNote, dest.ExplicitNote.String())
		if err != nil {
			return Result{}, err
		}
		for _, c := range explicit {
			if c.Path == dest.ExplicitNote {
				return Result{Type: linkmodel.NodeTypeNote, Path: c.Path}, nil
			}
		}
		if dest.SelfFallback != (vaultpath.Path{}) {
			return Result{Type: linkmodel.NodeTypeNote, Path: dest.SelfFallback}, nil
		}
	}
	result, err := lookupPath(src, dest.Fallback)
	if err != nil || result.Path != (vaultpath.Path{}) {
		return result, err
	}
	if path := lastPath(explicit, "", false, true); path != (vaultpath.Path{}) {
		return Result{Type: linkmodel.NodeTypeNote, Path: path}, nil
	}
	return Result{Type: linkmodel.NodeTypePhantom, Name: dest.PhantomName()}, nil
}

func lookupPath(src CandidateSource, path vaultpath.Path) (Result, error) {
	name := path.String()
	withSuffix := name + ".md"
	notes, err := src.PathCandidates(linkmodel.NodeTypeNote, name)
	if err != nil {
		return Result{}, err
	}
	suffix, err := src.PathCandidates(linkmodel.NodeTypeNote, withSuffix)
	if err != nil {
		return Result{}, err
	}
	for _, path := range []vaultpath.Path{
		lastPath(notes, name, true, false),
		lastPath(suffix, withSuffix, true, false),
		lastPath(notes, name, false, false),
		lastPath(suffix, withSuffix, false, false),
	} {
		if path != (vaultpath.Path{}) {
			return Result{Type: linkmodel.NodeTypeNote, Path: path}, nil
		}
	}
	assets, err := src.PathCandidates(linkmodel.NodeTypeAsset, name)
	if err != nil {
		return Result{}, err
	}
	path = lastPath(assets, name, true, false)
	if path == (vaultpath.Path{}) {
		path = lastPath(assets, name, false, false)
	}
	if path != (vaultpath.Path{}) {
		return Result{Type: linkmodel.NodeTypeAsset, Path: path}, nil
	}
	return Result{}, nil
}

func lastPath(candidates []PathCandidate, spelling string, exact, filesOnly bool) vaultpath.Path {
	var best vaultpath.Path
	for _, candidate := range candidates {
		if exact && candidate.Alias != spelling || filesOnly && candidate.Alias != candidate.Path.String() {
			continue
		}
		if best == (vaultpath.Path{}) || candidate.Path.String() > best.String() {
			best = candidate.Path
		}
	}
	return best
}
