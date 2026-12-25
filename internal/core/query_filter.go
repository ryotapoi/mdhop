package core

import (
	"fmt"
	"strings"

	"github.com/ryotapoi/mdhop/internal/diagnostic"
	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

type QueryFilterOptions struct {
	Hide         ExcludeConfig
	ViaInclude   ExcludeConfig
	ViaExclude   ExcludeConfig
	NoConfigHide bool
	NoConfigVia  bool
	Via          []string
}

type QueryFilter struct {
	hide    *ExcludeFilter
	include *ExcludeFilter
	exclude *ExcludeFilter
	via     vaultpath.NodeKey
}

func NewQueryFilter(cfg Config, opts QueryFilterOptions) (*QueryFilter, error) {
	var hide, include, exclude ExcludeConfig
	if !opts.NoConfigHide {
		hide = cfg.Query.Hide
	}
	if !opts.NoConfigVia {
		include = cfg.Query.Via.Include
		exclude = cfg.Exclude
		if cfg.Query.Via.Exclude != nil {
			exclude = *cfg.Query.Via.Exclude
		}
	}
	h, err := NewExcludeFilter(hide, opts.Hide.Paths, opts.Hide.Tags)
	if err != nil {
		return nil, fmt.Errorf("query hide: %w", err)
	}
	i, err := NewExcludeFilter(include, opts.ViaInclude.Paths, opts.ViaInclude.Tags)
	if err != nil {
		return nil, fmt.Errorf("query via include: %w", err)
	}
	e, err := NewExcludeFilter(exclude, opts.ViaExclude.Paths, opts.ViaExclude.Tags)
	if err != nil {
		return nil, fmt.Errorf("query via exclude: %w", err)
	}
	via, err := parseTypedVia(opts.Via)
	if err != nil {
		return nil, err
	}
	return &QueryFilter{hide: h, include: i, exclude: e, via: via}, nil
}

func (f *QueryFilter) IsHidden(info NodeInfo) bool {
	if f == nil || (info.Type != linkmodel.NodeTypeNote && info.Type != linkmodel.NodeTypeTag) {
		return false
	}
	return f.hide.Matches(info)
}

func (f *QueryFilter) AllowsVia(info NodeInfo) bool {
	if f == nil {
		return true
	}
	if f.via != nil && f.via != viaKeyOf(info) {
		return false
	}
	return (f.include == nil || f.include.Matches(info)) && !f.exclude.Matches(info)
}

func parseTypedVia(values []string) (vaultpath.NodeKey, error) {
	if len(values) == 0 {
		return nil, nil
	}
	if len(values) != 1 {
		return nil, fmt.Errorf("via: only one typed identifier is allowed")
	}
	typ, identifier, ok := strings.Cut(values[0], ":")
	if !ok || identifier == "" {
		return nil, fmt.Errorf("via: expected type:identifier with a non-empty identifier")
	}
	key := typedViaKey(linkmodel.NodeType(typ), identifier)
	if key == nil {
		return nil, diagnostic.Errorf("via: unsupported type %q", typ)
	}
	return key, nil
}

func typedViaKey(typ linkmodel.NodeType, identifier string) vaultpath.NodeKey {
	switch typ {
	case linkmodel.NodeTypeNote:
		return vaultpath.Normalize(identifier).NoteKey()
	case linkmodel.NodeTypeAsset:
		return vaultpath.Normalize(identifier).AssetKey()
	case linkmodel.NodeTypePhantom:
		return vaultpath.PhantomName(identifier)
	case linkmodel.NodeTypeTag:
		return vaultpath.TagName(withTagPrefix(identifier))
	default:
		return nil
	}
}

func viaKeyOf(info NodeInfo) vaultpath.NodeKey {
	if info.Type == linkmodel.NodeTypeNote || info.Type == linkmodel.NodeTypeAsset {
		return typedViaKey(info.Type, info.Path)
	}
	return typedViaKey(info.Type, info.Name)
}
