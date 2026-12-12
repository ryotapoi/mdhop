package testutil

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

const (
	InterpretationVersions = "testdata/interpretation-versions.golden"
	InterpretationCases    = "testdata/interpretation-cases.golden"
)

type InterpretationVersion struct {
	Number int
	Schema string
}

type InterpretationCase struct {
	Digest       string
	SinceVersion int
}

type InterpretationPins struct {
	Versions []InterpretationVersion
	Cases    map[string]InterpretationCase
}

func InterpretationDigest(data string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
}

func ParseInterpretationPins(versions, cases string) (InterpretationPins, error) {
	pins := InterpretationPins{Cases: make(map[string]InterpretationCase)}
	knownVersions := make(map[int]bool)
	var lastVersion int
	for line := range strings.SplitSeq(strings.TrimSuffix(versions, "\n"), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 2 {
			return pins, fmt.Errorf("%s: expected version and schema digest in %s", InterpretationVersions, line)
		}
		version, err := strconv.Atoi(fields[0])
		if err != nil || strconv.Itoa(version) != fields[0] || version <= lastVersion || !validInterpretationDigest(fields[1]) {
			return pins, fmt.Errorf("%s: expected ascending version and a SHA-256 digest in %s", InterpretationVersions, line)
		}
		pins.Versions = append(pins.Versions, InterpretationVersion{version, fields[1]})
		knownVersions[version] = true
		lastVersion = version
	}

	lastName := ""
	for line := range strings.SplitSeq(strings.TrimSuffix(cases, "\n"), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			return pins, fmt.Errorf("%s: expected case, digest and since_version in %s", InterpretationCases, line)
		}
		name, digest := fields[0], fields[1]
		version, err := strconv.Atoi(fields[2])
		if name <= lastName || strings.ContainsAny(name, " \r") || !validInterpretationDigest(digest) ||
			err != nil || strconv.Itoa(version) != fields[2] || !knownVersions[version] {
			return pins, fmt.Errorf("%s: expected sorted unique case names, SHA-256 digests and recorded versions in %s", InterpretationCases, line)
		}
		pins.Cases[name] = InterpretationCase{digest, version}
		lastName = name
	}
	return pins, nil
}

func validInterpretationDigest(digest string) bool {
	decoded, err := hex.DecodeString(digest)
	return err == nil && len(decoded) == sha256.Size && hex.EncodeToString(decoded) == digest
}

func (p InterpretationPins) Tables() (versions, cases string) {
	var versionTable, caseTable strings.Builder
	for _, version := range p.Versions {
		fmt.Fprintf(&versionTable, "%d\t%s\n", version.Number, version.Schema)
	}
	for _, name := range slices.Sorted(maps.Keys(p.Cases)) {
		c := p.Cases[name]
		fmt.Fprintf(&caseTable, "%s\t%s\t%d\n", name, c.Digest, c.SinceVersion)
	}
	return versionTable.String(), caseTable.String()
}

func CheckInterpretationHistory(base, current InterpretationPins) error {
	if len(current.Versions) < len(base.Versions) || !slices.Equal(base.Versions, current.Versions[:len(base.Versions)]) {
		return fmt.Errorf("%s: preserve all recorded version and schema digest rows and append new versions", InterpretationVersions)
	}
	baseVersion := base.Versions[len(base.Versions)-1].Number
	for _, name := range slices.Sorted(maps.Keys(base.Cases)) {
		before := base.Cases[name]
		after, exists := current.Cases[name]
		switch {
		case !exists:
			return fmt.Errorf("%s: retain the existing interpretation case %s", InterpretationCases, name)
		case before.Digest == after.Digest && before.SinceVersion != after.SinceVersion:
			return fmt.Errorf("%s: preserve since_version for unchanged case %s", InterpretationCases, name)
		case before.Digest != after.Digest && after.SinceVersion <= baseVersion:
			return fmt.Errorf("%s: case %s changed; raise indexInterpretationVersion and append a version for the new digest", InterpretationCases, name)
		}
	}
	return nil
}
