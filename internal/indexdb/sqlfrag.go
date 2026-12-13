package indexdb

import (
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	sqlite3 "modernc.org/sqlite/lib"

	"github.com/ryotapoi/mdhop/internal/linkmodel"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

const (
	NoteType    = "'" + string(linkmodel.NodeTypeNote) + "'"
	AssetType   = "'" + string(linkmodel.NodeTypeAsset) + "'"
	PhantomType = "'" + string(linkmodel.NodeTypePhantom) + "'"
	TagType     = "'" + string(linkmodel.NodeTypeTag) + "'"
)

func In(value, set string) string { return value + " IN (" + set + ")" }

func NotIn(value, set string) string { return value + " NOT IN (" + set + ")" }

func Placeholders(count int) string {
	return strings.TrimSuffix(strings.Repeat("?,", count), ",")
}

func IntList(ids []int64) string {
	var list []byte
	for _, id := range ids {
		if len(list) != 0 {
			list = append(list, ',')
		}
		list = strconv.AppendInt(list, id, 10)
	}
	return string(list)
}

func LinkTypeIn(column string, linkTypes []linkmodel.LinkType) (string, []any) {
	args := make([]any, len(linkTypes))
	for i, kind := range linkTypes {
		args[i] = kind
	}
	return In(column, Placeholders(len(args))), args
}

func PathGlob(column string, patterns []string) (string, []any) {
	parts := make([]string, 0, len(patterns))
	args := make([]any, 0, len(patterns))
	for _, pattern := range patterns {
		parts = append(parts, column+" GLOB ?")
		args = append(args, vaultpath.Normalize(pattern).String())
	}
	return strings.Join(parts, " OR "), args
}

func enumLiteral(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }

const (
	wikilinkModeSet  = "wikilink_mode IN ('" + string(linkmodel.WikilinkStrict) + "','" + string(linkmodel.WikilinkNearest) + "','" + string(linkmodel.WikilinkOff) + "')"
	hexKeysSelect    = "SELECT CAST(unhex(value) AS TEXT) FROM json_each(?)"
	selectedMetaKeys = " AND m.key IN (" + hexKeysSelect + ")"
)

func hexKeySet(keys []string) (string, error) {
	encoded := make([]string, len(keys))
	for i, key := range keys {
		encoded[i] = hex.EncodeToString([]byte(key))
	}
	value, err := json.Marshal(encoded)
	return string(value), err
}

func keySetFits(keys []string) bool {
	remaining := sqlite3.SQLITE_MAX_LENGTH - 1
	for _, key := range keys {
		remaining -= len(`"",`)
		if remaining < 0 || len(key) > remaining/2 {
			return false
		}
		remaining -= hex.EncodedLen(len(key))
	}
	return true
}
