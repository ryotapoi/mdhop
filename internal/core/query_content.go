package core

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/vaultpath"
)

func newQueryBody(diskPaths *vaultDiskPathResolver, source contentSource) *queryBody {
	body := &queryBody{}
	body.path, body.readErr = diskPaths.existingPath(vaultpath.Normalize(source.path))
	if os.IsNotExist(body.readErr) {
		body.readErr = fmt.Errorf("%w: %s", ErrFileNotFound, source.path)
	}
	if body.readErr == nil {
		body.fileInfo, body.readErr = checkStale(body.path, source.signature)
	}
	return body
}

func readHead(diskPaths *vaultDiskPathResolver, source contentSource, n int) ([]string, error) {
	return newQueryBody(diskPaths, source).head(n)
}

func (b *queryBody) head(n int) ([]string, error) {
	var head []string
	inFrontmatter := false
	err := b.scanPreview(0, func(index int, line previewLine) bool {
		if index == 0 {
			head = []string{}
			inFrontmatter = line.delimiter
		}
		if inFrontmatter {
			if index > 0 && line.closingDelimiter {
				inFrontmatter = false
				head = []string{}
				return true
			}
			if len(head) < n {
				head = append(head, line.text)
			}
			return true
		}
		if len(head) != 0 || !line.blank {
			head = append(head, line.text)
		}
		return len(head) < n
	})
	if err != nil {
		return nil, err
	}
	return head, nil
}

type queryBody struct {
	path     disk.Path
	fileInfo os.FileInfo
	readErr  error
	preview  []previewLine
	offset   int64
	eof      bool
	raw      string
	location bodyLocations
}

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

func (b *queryBodies) load(source contentSource) *queryBody {
	if body, ok := b.sources[source.path]; ok {
		return body
	}
	body := newQueryBody(b.diskPaths, source)
	b.sources[source.path] = body
	return body
}

func (b *queryBody) open() (*disk.Reader, error) {
	file, err := disk.Open(b.path)
	if err != nil {
		return nil, err
	}
	if err := b.checkFile(file); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func (b *queryBody) checkFile(file *disk.Reader) error {
	current, err := file.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(b.fileInfo, current) || signatureOf(b.fileInfo) != signatureOf(current) {
		return staleContentError(b.path.String())
	}
	return nil
}

func (b *queryBodies) readLocationText(body *queryBody) (string, error) {
	file, err := body.open()
	if err != nil {
		return "", err
	}
	defer file.Close()

	var text strings.Builder
	if size := body.fileInfo.Size(); size > 0 && int64(int(size)) == size {
		text.Grow(int(size))
	}
	if _, err := io.CopyBuffer(&text, struct{ io.Reader }{file}, b.buffer()); err != nil {
		return "", err
	}
	if err := body.checkFile(file); err != nil {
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

func (b *queryBody) scanPreview(start int, visit func(int, previewLine) bool) error {
	if b.readErr != nil {
		return b.readErr
	}
	for i := start; i < len(b.preview); i++ {
		if !visit(i, b.preview[i]) {
			return nil
		}
	}
	if b.eof {
		return nil
	}

	var source io.ReadSeeker
	var file *disk.Reader
	if b.location != nil {
		source = strings.NewReader(b.raw)
	} else {
		var err error
		file, err = b.open()
		if err != nil {
			return err
		}
		defer file.Close()
		source = file
	}
	if b.offset != 0 {
		if _, err := source.Seek(b.offset, io.SeekStart); err != nil {
			return err
		}
	}
	reader := bufio.NewReader(source)
	var buffer []byte
	for {
		line, size, err := readPreviewLine(reader, &buffer)
		if err == io.EOF {
			b.eof = true
			break
		}
		if err != nil {
			return err
		}
		b.offset += size
		index := len(b.preview)
		b.preview = append(b.preview, line)
		if index >= start && !visit(index, line) {
			break
		}
	}
	if file != nil {
		return b.checkFile(file)
	}
	return nil
}

func (b *queryBodies) readSnippets(sources []snippetSource, contextLines int) ([]SnippetEntry, error) {
	var snippets []SnippetEntry
	for _, source := range sources {
		start := max(0, source.lineStart-1-contextLines)
		body := b.load(source.contentSource)
		snippet := SnippetEntry{SourcePath: source.path, LineStart: start + 1}
		err := body.scanPreview(start, func(index int, line previewLine) bool {
			snippet.Lines = append(snippet.Lines, line.text)
			snippet.LineEnd = index + 1
			return snippet.LineEnd-source.lineEnd < contextLines
		})
		if err != nil {
			return nil, err
		}
		if source.lineStart > snippet.LineEnd || source.lineEnd > snippet.LineEnd {
			return nil, fmt.Errorf("%w: %s has been modified since last build", ErrSourceStale, source.path)
		}
		snippets = append(snippets, snippet)
	}
	return snippets, nil
}

func checkStale(fullPath disk.Path, indexedSignature fileSignature) (os.FileInfo, error) {
	info, err := disk.Stat(fullPath)
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("%w: %s", ErrFileNotFound, fullPath)
	}
	if err != nil {
		return nil, err
	}
	if signatureOf(info) != indexedSignature {
		return nil, staleContentError(fullPath.String())
	}
	return info, nil
}

func staleContentError(path string) error {
	return fmt.Errorf("%w: %s has been modified since last build", ErrSourceStale, filepath.Base(path))
}

const maxPreviewLineBytes = 65536

type previewLine struct {
	text             string
	blank            bool
	delimiter        bool
	closingDelimiter bool
}

func readPreviewLine(reader *bufio.Reader, buffer *[]byte) (previewLine, int64, error) {
	data := (*buffer)[:0]
	defer func() { *buffer = data }()
	var size, firstContent, endContent, dashes int64
	var last rune
	var newline bool
	for {
		char, width, err := reader.ReadRune()
		if err != nil {
			if err != io.EOF || size == 0 {
				return previewLine{}, 0, err
			}
			break
		}
		if char == '\n' {
			newline = true
			break
		}
		if !unicode.IsSpace(char) {
			if endContent == 0 {
				firstContent = size
			}
			endContent = size + int64(width)
			if char == '-' {
				dashes++
			}
		}
		size += int64(width)
		last = char
		if size <= maxPreviewLineBytes+1 {
			if char == utf8.RuneError && width == 1 {
				if err := reader.UnreadRune(); err != nil {
					return previewLine{}, 0, err
				}
				value, err := reader.ReadByte()
				if err != nil {
					return previewLine{}, 0, err
				}
				data = append(data, value)
			} else {
				data = utf8.AppendRune(data, char)
			}
		}
	}
	contentSize := size
	if last == '\r' {
		contentSize--
	}
	physicalSize := size
	if newline {
		physicalSize++
	}
	delimiter := dashes == 3 && endContent-firstContent == 3
	text := "[line omitted]"
	if contentSize <= maxPreviewLineBytes {
		text = string(data[:contentSize])
	}
	return previewLine{text: text, blank: endContent == 0, delimiter: delimiter, closingDelimiter: delimiter && firstContent == 0}, physicalSize, nil
}
