// Package sitearchive ports App\Support\StaticSiteArchive: the check, the
// staging and the publishing of an uploaded static site.
package sitearchive

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
)

const (
	MaxCompressedBytes = 1 << 30
	maxExtractedBytes  = 5 << 30
	maxEntries         = 100_000
	maxMetadataBytes   = 1 << 20
	maxPathBytes       = 4096
	block              = 512
	// PHP unpacks at most this much at once, so it sees damage up to there after the end of the tar.
	unpackAhead = 16 << 20
)

// Refused is the ValidationException of StaticSiteArchive.
type Refused struct{ Field, Message string }

func (e *Refused) Error() string { return e.Message }

func refuse(message string) error { return &Refused{"archive", message} }

var errUnreadable = refuse("The archive cannot be read.")

// Archive is an accepted site archive. SHA is the site version: the first 40
// hex characters of the SHA-256 of the archive.
type Archive struct {
	SHA   string `json:"sha"`
	Gzip  bool   `json:"is_gzip"`
	Strip int    `json:"strip_components"`
	Files int    `json:"file_count"`
	Bytes int64  `json:"total_bytes"`
}

// InspectFile checks a local archive.
func InspectFile(path string) (Archive, error) {
	file, err := os.Open(path)
	if err != nil {
		return Archive{}, errUnreadable
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return Archive{}, errUnreadable
	}
	if err := checkSize(info.Size()); err != nil {
		return Archive{}, err
	}
	return inspect(file)
}

func checkSize(size int64) error {
	if size == 0 {
		return refuse("The archive is empty.")
	}
	if size > MaxCompressedBytes {
		return refuse("The archive is larger than 1 GiB.")
	}
	return nil
}

// inspect accepts only regular files and directories with relative paths, so
// tar can extract the archive on a server without links, devices, or paths
// outside the work directory. An error of source is returned as it is.
func inspect(source io.Reader) (Archive, error) {
	hash := sha256.New()
	raw := bufio.NewReaderSize(io.TeeReader(source, hash), 64<<10)
	start, err := raw.Peek(2)
	if err != nil && err != io.EOF {
		return Archive{}, err
	}
	a := Archive{Gzip: bytes.Equal(start, []byte{0x1f, 0x8b})}
	var tar io.Reader = raw
	members := &gzipMembers{raw: raw}
	if a.Gzip {
		tar = members
	}
	if err := a.readTar(tar); err != nil {
		return Archive{}, err
	}
	if a.Gzip {
		if err := members.finish(); err != nil {
			return Archive{}, err
		}
	}
	if _, err := io.Copy(io.Discard, raw); err != nil {
		return Archive{}, err
	}
	a.SHA = version(hash)
	return a, nil
}

func version(hash hash.Hash) string { return hex.EncodeToString(hash.Sum(nil))[:40] }

func hashSHA(source io.Reader) (string, error) {
	hash := sha256.New()
	_, err := io.Copy(hash, source)
	return version(hash), err
}

// gzipMembers unpacks every gzip member, as gzip does for `tar -xz`. A member
// without an end is no error here: the tar reader sees that data is missing.
type gzipMembers struct {
	raw    *bufio.Reader
	member *gzip.Reader
	open   bool
}

func (g *gzipMembers) Read(p []byte) (int, error) {
	for {
		if !g.open {
			// zlib refuses a wrong header before it has all of its 10 bytes.
			start, err := g.raw.Peek(4)
			if len(start) == 0 {
				return 0, err
			}
			if len(start) > 1 && !bytes.HasPrefix(start, []byte{0x1f, 0x8b}) || len(start) > 3 && (start[2] != 8 || start[3] >= 0x20) {
				return 0, errUnreadable
			}
			if g.member == nil {
				g.member, err = gzip.NewReader(g.raw)
			} else {
				err = g.member.Reset(g.raw)
			}
			if err != nil {
				return 0, unpackError(err)
			}
			g.member.Multistream(false)
			g.open = true
		}
		n, err := g.member.Read(p)
		if err == io.EOF {
			g.open = false
			if n == 0 {
				continue
			}
			err = nil
		}
		return n, unpackError(err)
	}
}

func unpackError(err error) error {
	var corrupt flate.CorruptInputError
	switch {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return io.EOF
	case errors.As(err, &corrupt), errors.Is(err, gzip.ErrHeader), errors.Is(err, gzip.ErrChecksum):
		return errUnreadable
	}
	return err
}

// finish checks the rest of the member after the end of the tar.
func (g *gzipMembers) finish() error {
	if !g.open {
		return nil
	}
	_, err := io.CopyN(io.Discard, g.member, unpackAhead)
	if err = unpackError(err); err == io.EOF {
		return nil
	}
	return err
}

func (a *Archive) readTar(tar io.Reader) error {
	var longName *string
	var pax paxHeader
	top, topFile, dots := map[string]bool{}, false, map[int]bool{}
	header, empty := make([]byte, block), make([]byte, block)
	for entries := 1; ; entries++ {
		n, err := io.ReadFull(tar, header)
		if err == io.EOF || err == nil && bytes.Equal(header, empty) {
			break
		}
		if err != nil {
			if err == io.ErrUnexpectedEOF && n > 0 {
				return refuse("The archive is truncated.")
			}
			return err
		}
		if entries > maxEntries {
			return refuse("The archive has more than 100,000 entries.")
		}
		if !validChecksum(header) {
			return errNoTar
		}
		kind := header[156]
		size, err := number(header[124:136])
		if err != nil {
			return err
		}
		if kind == 'L' || kind == 'x' || kind == 'g' {
			if size > maxMetadataBytes {
				return refuse("The archive has an entry with too much metadata.")
			}
			data := make([]byte, size)
			if err := readData(tar, size, data); err != nil {
				return err
			}
			if kind == 'L' {
				name := strings.TrimRight(string(data), "\x00")
				longName = &name
				continue
			}
			records, err := paxRecords(string(data))
			if err != nil {
				return err
			}
			if kind == 'x' {
				pax = records
			} else if records.path != nil || records.size != nil {
				return refuse("The archive has a global header that changes entry paths or sizes.")
			}
			continue
		}

		name := headerName(header)
		if longName != nil {
			name = *longName
		} else if pax.path != nil {
			name = *pax.path
		}
		if pax.size != nil {
			size = *pax.size
		}
		longName, pax = nil, paxHeader{}
		isFile := kind == '0' || kind == 0 || kind == '7'
		if !isFile && kind != '5' {
			return refuse("The archive entry " + display(name) + " is a link, a device, or another special file. Only regular files and directories are allowed.")
		}
		if !isFile && size > 0 {
			return refuse("The archive entry " + display(name) + " is a directory with data.")
		}
		segments, err := pathSegments(name)
		if err != nil {
			return err
		}
		if isFile {
			a.Files++
			if size > maxExtractedBytes || a.Bytes+size > maxExtractedBytes {
				return refuse("The extracted site is larger than 5 GiB.")
			}
			a.Bytes += size
		}
		if err := readData(tar, size, nil); err != nil {
			return err
		}
		leading := slices.IndexFunc(segments, func(segment string) bool { return segment != "." })
		if leading < 0 {
			leading = len(segments)
		}
		dots[leading] = true
		parts := slices.DeleteFunc(segments, func(segment string) bool { return segment == "" || segment == "." })
		if len(parts) == 0 || parts[0] == "__MACOSX" || len(parts) == 1 && parts[0] == ".DS_Store" {
			continue
		}
		top[parts[0]] = true
		topFile = topFile || isFile && len(parts) == 1
	}
	if a.Files == 0 {
		return refuse("The archive contains no files.")
	}
	// GNU tar counts a leading "./" as a path component, so --strip-components covers it too.
	if len(top) == 1 && !topFile && len(dots) == 1 {
		for leading := range dots {
			a.Strip = leading + 1
		}
	}
	return nil
}

var errNoTar = refuse("The file is not a tar archive, or it is damaged.")

// readData reads the data of an entry and its padding to the next block. keep
// gets the data, and can be nil.
func readData(tar io.Reader, size int64, keep []byte) error {
	padding := (block - size%block) % block
	_, err := io.ReadFull(tar, keep)
	if err == nil {
		_, err = io.CopyN(io.Discard, tar, size-int64(len(keep))+padding)
	}
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return refuse("The archive is truncated.")
	}
	return err
}

func validChecksum(header []byte) bool {
	digits := strings.Trim(string(header[148:156]), "\x00 ")
	stored, err := strconv.ParseInt(digits, 8, 64)
	if err != nil || digits[0] == '+' || digits[0] == '-' {
		return false
	}
	var unsigned, signed int64
	for i, b := range header {
		if i >= 148 && i < 156 {
			b = ' '
		}
		unsigned += int64(b)
		signed += int64(int8(b))
	}
	// Some old tar writers sum signed bytes, GNU tar accepts both.
	return stored == unsigned || stored == signed
}

// number reads octal digits, or base 256 when the first byte has the high bit set.
func number(field []byte) (int64, error) {
	if field[0]&0x80 != 0 {
		if field[0] == 0xff {
			return 0, refuse("The archive has an entry with a negative size.")
		}
		value := int64(field[0] & 0x7f)
		for _, b := range field[1:] {
			if value > math.MaxInt64/256 {
				return 0, refuse("The archive has an entry that is too large.")
			}
			value = value*256 + int64(b)
		}
		return value, nil
	}
	digits := strings.Trim(string(field), "\x00 ")
	if digits == "" {
		return 0, nil
	}
	value, err := strconv.ParseInt(digits, 8, 64)
	if err != nil || digits[0] == '+' || digits[0] == '-' {
		return 0, errNoTar
	}
	return value, nil
}

func headerName(header []byte) string {
	name := cString(header[:100])
	// POSIX ustar ("ustar\0") stores the start of long paths in the prefix field. GNU tar ("ustar  ") uses that space for other data.
	if string(header[257:263]) == "ustar\x00" {
		if prefix := cString(header[345:500]); prefix != "" {
			name = prefix + "/" + name
		}
	}
	return name
}

func cString(field []byte) string {
	text, _, _ := bytes.Cut(field, []byte{0})
	return string(text)
}

type paxHeader struct {
	path *string
	size *int64
}

func isDigits(text string) bool {
	return text != "" && strings.Trim(text, "0123456789") == ""
}

func paxRecords(data string) (paxHeader, error) {
	damaged := refuse("The archive has damaged extended headers.")
	var records paxHeader
	for data != "" {
		digits, _, found := strings.Cut(data, " ")
		length, err := strconv.Atoi(digits)
		if !found || !isDigits(digits) || err != nil || length <= len(digits)+1 || length > len(data) {
			return records, damaged
		}
		key, value, _ := strings.Cut(data[len(digits)+1:length-1], "=")
		data = data[length:]
		switch {
		case strings.HasPrefix(key, "GNU.sparse"):
			return records, refuse("The archive contains sparse files, which are not supported.")
		case key == "path":
			if strings.Contains(value, "\x00") {
				return records, errNUL
			}
			records.path = &value
		case key == "size":
			size, err := strconv.ParseInt(value, 10, 64)
			if !isDigits(value) || len(value) > 18 || err != nil {
				return records, damaged
			}
			records.size = &size
		}
	}
	return records, nil
}

var errNUL = refuse("The archive has a path with a NUL byte.")

func pathSegments(path string) ([]string, error) {
	switch {
	case path == "" || len(path) > maxPathBytes:
		return nil, refuse("The archive has an entry with an empty or too long path.")
	case strings.Contains(path, "\x00"):
		return nil, errNUL
	case path[0] == '/':
		return nil, refuse("The archive entry " + display(path) + " has an absolute path. Only relative paths are allowed.")
	}
	segments := strings.Split(path, "/")
	if slices.Contains(segments, "..") {
		return nil, refuse("The archive entry " + display(path) + ` points outside the site with "..".`)
	}
	return segments, nil
}

// display quotes a path for a message. Each byte that is no printable ASCII becomes "?".
func display(path string) string {
	text := []byte(path)
	for i, b := range text {
		if b < 0x20 || b > 0x7e {
			text[i] = '?'
		}
	}
	if len(text) > 120 {
		return fmt.Sprintf(`"%s..."`, bytes.TrimRight(text[:120], " "))
	}
	return `"` + string(text) + `"`
}
