package core

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type BuildComparison struct {
	Compared   bool
	Retargeted []RetargetedLink
}

// RetargetedLink describes a surviving basename link whose target changed.
type RetargetedLink struct {
	SourcePath string
	Line       int
	RawLink    string
	Name       string
	OldTarget  string
	NewTarget  *string
}

type basenameLink struct {
	source, raw, name string
	line              int
	target            *string
}

func populateBuildComparison(report *BuildComparison, previous, next disk.Path) error {
	if report == nil {
		return nil
	}
	oldLinks, err := loadBuildBasenameLinks(previous, true)
	if err != nil {
		return fmt.Errorf("read previous index for retargeting: %w", err)
	}
	if oldLinks == nil {
		return nil
	}
	if previous != next {
		newLinks, err := loadBuildBasenameLinks(next, false)
		if err != nil {
			return fmt.Errorf("read new index for retargeting: %w", err)
		}
		report.Retargeted = retargetedLinks(oldLinks, newLinks, nil)
	}
	report.Compared = true
	return nil
}

func loadBuildBasenameLinks(path disk.Path, previous bool) ([]basenameLink, error) {
	if previous {
		info, err := disk.Stat(path)
		if os.IsNotExist(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, nil
		}
	}
	db, err := openDBWithAccess(path, sqliteReadOnly)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if previous {
		version, err := indexVersion(db)
		if err != nil {
			err = classifyIndexOpenError(path, err)
			if errors.Is(err, ErrIndexNotFound) {
				return nil, nil
			}
			return nil, unreadablePreviousIndex(path, err)
		}
		if version != indexInterpretationVersion {
			return nil, nil
		}
	}
	links, err := readBasenameLinks(db)
	if err != nil && previous {
		var sqliteErr *sqlite.Error
		if errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_ERROR &&
			errors.Is(checkIndexSchema(db), ErrIndexRequiresRebuild) {
			return nil, nil
		}
		return nil, unreadablePreviousIndex(path, err)
	}
	return links, classifyIndexOpenError(path, err)
}

func unreadablePreviousIndex(path disk.Path, cause error) error {
	if isDamagedSQLiteIndex(cause) {
		return nil
	}
	var sqliteErr *sqlite.Error
	if errors.As(cause, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_READONLY_ROLLBACK {
		info, err := disk.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			_, err := modeOfUnreadableSymlinkTarget(path, cause)
			return err
		}
	}
	return cause
}

func readBasenameLinks(db dbExecer) ([]basenameLink, error) {
	typeSQL, args := linkTypeSQLIn("e.link_type", wikiBasenameLinkTypes)
	rows, err := db.Query(`SELECT src.path, e.line_start, e.raw_link, e.wiki_syntax, e.link_type, e.in_table, tgt.path
		FROM edges e
		JOIN nodes src ON src.id = e.source_id
		JOIN nodes tgt ON tgt.id = e.target_id
		WHERE src.type='note' AND src.exists_flag=1
		  AND `+typeSQL+`
		  AND ((tgt.type IN ('note', 'asset') AND tgt.exists_flag=1) OR tgt.type='phantom')
		ORDER BY e.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	links := make([]basenameLink, 0)
	for rows.Next() {
		var link basenameLink
		var syntax string
		var linkType linkmodel.LinkType
		var inTable bool
		if err := rows.Scan(&link.source, &link.line, &link.raw, &syntax, &linkType, &inTable, &link.target); err != nil {
			return nil, err
		}
		if name, ok := indexedBasenameLinkName(link.raw, syntax, linkType, inTable); ok {
			link.name = name
			links = append(links, link)
		}
	}
	return links, rows.Err()
}

func retargetedLinks(previous, next []basenameLink, movedFromTo map[string]string) []RetargetedLink {
	type occurrenceKey struct{ source, name string }
	byName := make(map[occurrenceKey][]*string)
	for _, link := range previous {
		key := occurrenceKey{pathAfterMove(link.source, movedFromTo), vaultpath.MatchKey(link.name)}
		byName[key] = append(byName[key], link.target)
	}
	var changed []RetargetedLink
	for _, link := range next {
		key := occurrenceKey{link.source, vaultpath.MatchKey(link.name)}
		old := byName[key]
		if len(old) == 0 {
			continue
		}
		byName[key] = old[1:]
		if old[0] == nil || (link.target != nil && pathAfterMove(*old[0], movedFromTo) == *link.target) {
			continue
		}
		changed = append(changed, RetargetedLink{
			SourcePath: link.source,
			Line:       link.line,
			RawLink:    link.raw,
			Name:       link.name,
			OldTarget:  *old[0],
			NewTarget:  link.target,
		})
	}
	slices.SortStableFunc(changed, func(a, b RetargetedLink) int {
		return cmp.Or(cmp.Compare(a.SourcePath, b.SourcePath), cmp.Compare(a.Line, b.Line), cmp.Compare(a.RawLink, b.RawLink))
	})
	return changed
}
