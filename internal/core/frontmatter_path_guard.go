package core

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/linkparse"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/mutation"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type pathGuardEdge struct {
	rawLink         string
	sourcePath      string
	targetType      linkmodel.NodeType
	targetPath      string
	linkType        linkmodel.LinkType
	referenceTarget string
	sourceID        int64
	lineStart       int
	inTable         bool
}

func validateMovedOutsideRawPath(move moveInfo, link linkOccur) error {
	if link.IsRelative() && resolveToVaultRelative(move.from.String(), link) != resolveToVaultRelative(move.to.String(), link) {
		return diagnostic.Errorf("non-rewritable link %q in %s would change destination after this operation; frontmatter_path values cannot be rewritten", link.RawLink(), move.from)
	}
	return nil
}

type moveLinkMeaning struct {
	diskPaths *vaultDiskPathResolver
	maps      *dirMoveMaps
	moved     []movedFileRewrite
}

type mutationLinkMeaning struct {
	resolve *resolveMaps
	move    *moveLinkMeaning
}

func (input mutationLinkMeaning) check(plan mutation.Plan, db *indexdb.MutationWriter) (mutation.CheckedLinkMeaning, error) {
	switch plan.Operation() {
	case "add", "disambiguate":
		if input.resolve == nil {
			return mutation.CheckedLinkMeaning{}, fmt.Errorf("missing link resolution inputs for %s", plan.Operation())
		}
		if err := validateFrontmatterPathEdges(db, input.resolve, nil, nil); err != nil {
			return mutation.CheckedLinkMeaning{}, err
		}
	case "move":
		if input.move == nil {
			return mutation.CheckedLinkMeaning{}, fmt.Errorf("missing move link inputs")
		}
		move := input.move
		if _, _, err := planMoveReferenceRewrites(move.diskPaths, db, move.maps, move.moved, false); err != nil {
			return mutation.CheckedLinkMeaning{}, err
		}
	default:
		return mutation.CheckedLinkMeaning{}, nil
	}
	return mutation.AttestLinkMeaning(plan, db), nil
}

// movedFromTo adjusts both source and target paths before re-resolving indexed
// frontmatter and reference edges. Move can supply a planner for reference
// definitions whose destinations can be rewritten.
func validateFrontmatterPathEdges(db indexdb.Querier, rm *resolveMaps, movedFromTo map[string]string, planReferenceRewrite func(pathGuardEdge, string, string) (bool, error)) error {
	// Phantom targets (exists_flag = 0) stay in: their basename raws must be
	// checked for ambiguity below. Other exists_flag = 0 targets (deleted
	// but still referenced) are excluded: their raw values are already stale
	// and re-resolve from scratch on the next build.
	typeSQL, args := indexdb.LinkTypeIn("e.link_type", guardedPathLinkTypes)
	rows, err := db.Query(`SELECT e.raw_link, sn.path, tn.type, COALESCE(tn.path,''), e.link_type, COALESCE(e.reference_target,''), sn.id, COALESCE(e.line_start, 0), e.in_table
		FROM edges e
		JOIN nodes sn ON sn.id = e.source_id AND sn.exists_flag = 1
		JOIN nodes tn ON tn.id = e.target_id AND (tn.exists_flag = 1 OR tn.type = ?)
		WHERE `+typeSQL, append([]any{linkmodel.NodeTypePhantom}, args...)...)
	if err != nil {
		return err
	}
	defer rows.Close()

	var edges []pathGuardEdge
	for rows.Next() {
		var e pathGuardEdge
		if err := rows.Scan(&e.rawLink, &e.sourcePath, &e.targetType, &e.targetPath, &e.linkType, &e.referenceTarget, &e.sourceID, &e.lineStart, &e.inTable); err != nil {
			return err
		}
		edges = append(edges, e)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, e := range edges {
		occ, ok := linkparse.FrontmatterPath(e.rawLink, 0)
		if e.linkType.HasReferenceDefinition() {
			occ, ok = linkparse.MarkdownOccurrence(e.referenceTarget, e.rawLink, e.linkType, 0)
		}
		if !ok {
			continue
		}
		if rm.mode.UsesNearestBasename() && e.linkType.IsRawPath() && occ.IsBasename() {
			continue
		}
		// Reject ambiguous basenames even when the existing target is an
		// asset: note candidates take priority over the asset on a full build.
		if occ.IsBasename() && isAmbiguousBasenameLink(occ.Target(), rm) {
			candidates := ambiguousCandidates(occ.Target(), rm)
			return diagnostic.Errorf("%w: non-rewritable link %q in %s (candidates: %s; frontmatter_path values and reference definitions cannot be rewritten)", ErrAmbiguousLink, e.rawLink, e.sourcePath, strings.Join(candidates, ", "))
		}
		if e.targetType == linkmodel.NodeTypePhantom {
			if occ.IsRelative() {
				if to, moved := movedFromTo[e.sourcePath]; moved && filepath.Clean(filepath.Join(filepath.Dir(to), occ.Target())) != filepath.Clean(filepath.Join(filepath.Dir(e.sourcePath), occ.Target())) {
					return diagnostic.Errorf("non-rewritable link %q in %s would change destination after this operation; frontmatter_path values and reference definitions cannot be rewritten", e.rawLink, e.sourcePath)
				}
			}
			// Unresolved values stay unresolved or get promoted to a unique node.
			continue
		}
		sourcePath := e.sourcePath
		if to, moved := movedFromTo[sourcePath]; moved {
			sourcePath = to
		}
		expected := e.targetPath
		if to, moved := movedFromTo[expected]; moved {
			expected = to
		}
		resolved, err := resolveFrontmatterPathDry(sourcePath, occ, rm)
		if (err != nil || resolved != expected) && planReferenceRewrite != nil && e.linkType.HasReferenceDefinition() && e.targetType == linkmodel.NodeTypeNote {
			planned, planErr := planReferenceRewrite(e, sourcePath, expected)
			if planErr != nil {
				return planErr
			}
			if planned {
				continue
			}
		}
		if err != nil {
			return diagnostic.Errorf("%w (non-rewritable link %q in %s cannot be rewritten; update it first)", err, e.rawLink, sourcePath)
		}
		if resolved != expected {
			return diagnostic.Errorf("non-rewritable link %q in %s would no longer resolve to %s after this operation and cannot be rewritten; update the value or definition first", e.rawLink, sourcePath, expected)
		}
	}
	return nil
}

// resolveFrontmatterPathDry resolves a frontmatter_path link against rm
// without creating phantom nodes, returning the resolved vault path ("" if
// the value would become a phantom).
func resolveFrontmatterPathDry(sourcePath string, link linkOccur, rm *resolveMaps) (string, error) {
	resolved, _, err := resolveExistingLink(vaultpath.Normalize(sourcePath), link, rm)
	if err != nil {
		return "", err
	}
	return resolved.String(), nil
}
