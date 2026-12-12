package vaultpath

import (
	"database/sql/driver"
	"path/filepath"
	"strings"
)

type NodeKey interface {
	driver.Valuer
	String() string
	nodeKey()
}

type NamedNodeKey interface {
	NodeKey
	namedNodeKey()
}

type NoteKey struct{ note string }
type AssetBasenameKey struct{ assetBasename string }
type NotePathKey struct{ notePath Path }
type AssetKey struct{ assetPath Path }
type TagKey struct{ tag string }
type PhantomKey struct{ phantom string }

func NoteName(path Path) NoteKey {
	return ParseNoteName(path.String())
}

func ParseNoteName(name string) NoteKey {
	return NoteKey{strings.TrimSuffix(MatchKey(name), ".md")}
}

func NoteBasename(path Path) NoteKey {
	return MatchNoteBasename(Basename(path.String()))
}

func AssetBasename(path Path) AssetBasenameKey {
	return MatchAssetBasename(filepath.Base(path.String()))
}

func MatchNoteBasename(name string) NoteKey {
	return NoteKey{MatchKey(name)}
}

func MatchAssetBasename(name string) AssetBasenameKey {
	return AssetBasenameKey{MatchKey(name)}
}

func (k AssetBasenameKey) String() string { return k.assetBasename }

func (p Path) NoteKey() NotePathKey      { return NotePathKey{p} }
func (p Path) AssetKey() AssetKey        { return AssetKey{p} }
func TagName(name string) TagKey         { return TagKey{MatchKey(name)} }
func PhantomName(name string) PhantomKey { return PhantomKey{MatchKey(name)} }

func (k NoteKey) String() string     { return k.note }
func (k NotePathKey) String() string { return "note:path:" + k.notePath.String() }
func (k AssetKey) String() string    { return "asset:path:" + k.assetPath.String() }
func (k TagKey) String() string      { return "tag:name:" + k.tag }
func (k PhantomKey) String() string  { return "phantom:name:" + k.phantom }

func (k NotePathKey) Value() (driver.Value, error) { return k.String(), nil }
func (k AssetKey) Value() (driver.Value, error)    { return k.String(), nil }
func (k TagKey) Value() (driver.Value, error)      { return k.String(), nil }
func (k PhantomKey) Value() (driver.Value, error)  { return k.String(), nil }

func (NotePathKey) nodeKey()     {}
func (AssetKey) nodeKey()        {}
func (TagKey) nodeKey()          {}
func (PhantomKey) nodeKey()      {}
func (TagKey) namedNodeKey()     {}
func (PhantomKey) namedNodeKey() {}
