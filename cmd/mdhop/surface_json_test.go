package main

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ryotapoi/mdhop/internal/testutil"
)

func TestJSONOutputGolden(t *testing.T) {
	surfaces := map[string]string{
		"printAddJSON":           "add",
		"printBuildJSON":         "build",
		"printCacheListJSON":     "cache-list",
		"printRewrittenJSON":     "convert/disambiguate",
		"printDeleteJSON":        "delete",
		"printDiagnoseJSON":      "diagnose",
		"printGraphJSON":         "graph",
		"printInspectJSON":       "inspect",
		"printMentionsJSON":      "mentions",
		"printMetaCheckJSON":     "meta-check",
		"printMetaValidateJSON":  "meta-validate",
		"printMoveJSON":          "move (file)",
		"printMoveDirJSON":       "move (directory)",
		"printQueryJSON":         "query",
		"printReachableJSON":     "reachable",
		"printResolveJSON":       "resolve",
		"printRewriteResultJSON": "repair/simplify",
		"printSearchJSON":        "search",
		"printSearchCountJSON":   "search (count)",
		"printSetJSON":           "set",
		"printStatsJSON":         "stats",
		"printStatusJSON":        "status",
		"printUpdateJSON":        "update",
	}

	payloads := jsonEncoderPayloads(t)
	lines := make(map[string]bool)
	for formatter, types := range payloads {
		surface, ok := surfaces[formatter]
		if !ok {
			t.Errorf("%s: register the command and output variant in the golden test", formatter)
			continue
		}
		delete(surfaces, formatter)
		path := surface + " $"
		for _, typ := range types {
			collectJSONType(t, lines, path, typ, false, false)
		}
	}
	for formatter := range surfaces {
		t.Errorf("%s: no call to the JSON encoder", formatter)
	}
	if !t.Failed() {
		testutil.CheckGolden(t, "testdata/json-output.golden", []byte(strings.Join(slices.Sorted(maps.Keys(lines)), "\n")+"\n"), *updateGolden)
	}
}

func jsonFieldPath(path, name string) string {
	return path + "[" + strconv.Quote(name) + "]"
}
