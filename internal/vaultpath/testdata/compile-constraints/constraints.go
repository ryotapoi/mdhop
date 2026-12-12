package constraints

import "github.com/ryotapoi/mdhop/internal/vaultpath"

var _ = vaultpath.Path("a.md")
var _ = vaultpath.NoteKey("a")
var _ = vaultpath.NoteName("a.md")
var _ vaultpath.NotePathKey = vaultpath.Normalize("a.md").AssetKey()
var _ vaultpath.AssetKey = vaultpath.TagName("a.md")
var _ vaultpath.TagKey = vaultpath.Normalize("a.md").NoteKey()

var _ = vaultpath.NotePathKey(vaultpath.Normalize("a.md").AssetKey())
var _ = vaultpath.NoteKey(vaultpath.TagName("#a"))

var noteBasenames map[vaultpath.NoteKey]vaultpath.Path
var assetBasenames map[vaultpath.AssetBasenameKey]vaultpath.Path
var _ = noteBasenames[vaultpath.AssetBasename(vaultpath.Normalize("a.png"))]
var _ = assetBasenames[vaultpath.NoteBasename(vaultpath.Normalize("a.png.md"))]
var _ = noteBasenames["a"]
var _ = assetBasenames["a.png"]
var _ = vaultpath.NoteKey(vaultpath.MatchAssetBasename("a"))
var _ = vaultpath.AssetBasenameKey(vaultpath.MatchNoteBasename("a"))
