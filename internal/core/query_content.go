package core

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func previewSourcePath(diskPaths *vaultDiskPathResolver, source contentSource) (string, error) {
	fullPath, err := diskPaths.existingPath(source.path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("%w: %s", ErrFileNotFound, source.path)
		}
		return "", err
	}
	return fullPath, checkStale(fullPath, source.mtime)
}

func readHead(diskPaths *vaultDiskPathResolver, source contentSource, n int) ([]string, error) {
	fullPath, err := previewSourcePath(diskPaths, source)
	if err != nil {
		return nil, err
	}
	lines, err := readFileLines(fullPath, nil)
	if err != nil || len(lines) == 0 {
		return nil, err
	}
	return copyPreviewLines(headLines(lines, n)), nil
}

func headLines(lines []string, n int) []string {
	// Skip frontmatter.
	fmEnd := frontmatterEnd(lines)
	start := 0
	if fmEnd > 0 {
		start = fmEnd + 1
	}

	// Skip leading blank lines.
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}

	end := len(lines)
	if n < len(lines)-start {
		end = start + n
	}

	return lines[start:end]
}

type queryBody struct {
	raw      string
	readErr  error
	rawLines []string
	location *locationFile
}

type queryBodyRead int

const (
	readPreviewBody queryBodyRead = iota
	readLocationBody
)

type queryBodies struct {
	diskPaths  *vaultDiskPathResolver
	sources    map[string]*queryBody
	readBuffer []byte
}

func newQueryBodies(vault string) *queryBodies {
	return &queryBodies{
		diskPaths: newReadVaultDiskPathResolver(vault),
		sources:   make(map[string]*queryBody),
	}
}

func (b *queryBodies) load(source contentSource, read queryBodyRead) *queryBody {
	if body, ok := b.sources[source.path]; ok {
		return body
	}
	body := &queryBody{}
	fullPath, err := previewSourcePath(b.diskPaths, source)
	if err == nil {
		switch read {
		case readPreviewBody:
			body.rawLines, err = readFileLines(fullPath, b.buffer())
		case readLocationBody:
			body.raw, err = b.readLocationText(fullPath)
		}
	}
	body.readErr = err
	b.sources[source.path] = body
	return body
}

func (b *queryBodies) readLocationText(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	var text strings.Builder
	if info, err := file.Stat(); err == nil {
		size := info.Size()
		if size > 0 && int64(int(size)) == size {
			text.Grow(int(size))
		}
	}
	if _, err := io.CopyBuffer(&text, struct{ io.Reader }{file}, b.buffer()); err != nil {
		return "", err
	}
	return text.String(), nil
}

func (b *queryBodies) buffer() []byte {
	if b.readBuffer == nil {
		b.readBuffer = make([]byte, 32*1024)
	}
	return b.readBuffer
}

func (b *queryBodies) previewLines(source contentSource) ([]string, error) {
	body := b.load(source, readPreviewBody)
	if body.readErr != nil {
		return nil, body.readErr
	}
	if body.rawLines == nil {
		lines, err := scanBodyLines(strings.NewReader(body.raw), b.buffer())
		if err != nil {
			return nil, err
		}
		body.rawLines = lines
		body.raw = ""
	}
	return body.rawLines, nil
}

func copyPreviewLines(lines []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = strings.TrimSuffix(line, "\r")
	}
	return out
}

func (b *queryBodies) readSnippets(sources []snippetSource, contextLines int) ([]SnippetEntry, error) {
	var snippets []SnippetEntry

	for _, source := range sources {
		lines, err := b.previewLines(source.contentSource)
		if err != nil {
			return nil, err
		}
		if source.lineStart > len(lines) || source.lineEnd > len(lines) {
			return nil, fmt.Errorf("%w: %s has been modified since last build", ErrSourceStale, source.path)
		}
		// line_start and line_end are 1-based.
		start := 0
		if contextLines < source.lineStart-1 {
			start = source.lineStart - 1 - contextLines
		}
		end := len(lines)
		if contextLines < len(lines)-source.lineEnd {
			end = source.lineEnd + contextLines
		}

		snippets = append(snippets, SnippetEntry{
			SourcePath: source.path,
			LineStart:  start + 1, // back to 1-based
			LineEnd:    end,
			Lines:      copyPreviewLines(lines[start:end]),
		})
	}

	return snippets, nil
}

func checkStale(fullPath string, dbMtime int64) error {
	info, err := os.Stat(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: %s", ErrFileNotFound, fullPath)
		}
		return err
	}
	if info.ModTime().Unix() != dbMtime {
		return fmt.Errorf("%w: %s has been modified since last build", ErrSourceStale, filepath.Base(fullPath))
	}
	return nil
}

func readFileLines(path string, buffer []byte) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	return scanBodyLines(f, buffer)
}

func scanBodyLines(r io.Reader, buffer []byte) ([]string, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(buffer, bufio.MaxScanTokenSize)
	scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		advance, line, err := bufio.ScanLines(data, atEOF)
		if line != nil {
			// Keep the CR for source locations while retaining Scanner's token limit.
			line = bytes.TrimSuffix(data[:advance], []byte("\n"))
		}
		return advance, line, err
	})
	lines := []string{}
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	return lines, scanner.Err()
}
