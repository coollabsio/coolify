package databaseimport

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
)

// scanBytes limits the scan here. The restore scans the whole file again in the container.
const scanBytes = 50 << 20

// The longer extensions come first.
var allowedExtensions = []string{"archive.gz", "sqlite3.gz", "sqlite.gz", "bson.gz", "archive", "sqlite3", "sql.gz", "tar.gz", "sqlite",
	"db.gz", "dump", "bson", "sql", "zip", "tar", "tgz", "bak", "bz2", "dmp", "gz", "xz", "db"}

var dangerousExtensions = []string{"asp", "aspx", "bat", "bash", "cgi", "cmd", "com", "exe", "htm", "html", "jar", "js", "jsp",
	"php", "php3", "php4", "php5", "phtml", "pl", "ps1", "py", "rb", "sh"}

// extensionOf is extensionFor(). It is empty for a name that a backup cannot have.
func extensionOf(name string) string {
	name = strings.ToLower(name)
	for _, extension := range allowedExtensions {
		if stem, ok := strings.CutSuffix(name, "."+extension); ok {
			if stem == "" || strings.HasSuffix(stem, ".") || slices.ContainsFunc(strings.Split(stem, "."), func(part string) bool { return slices.Contains(dangerousExtensions, part) }) {
				return ""
			}
			return extension
		}
	}
	return ""
}

// fileRunsPrograms is fileContainsPostgresqlProgramExecution(). Like PHP, it does not read bz2 and xz files.
func fileRunsPrograms(path string) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	magic := make([]byte, 6)
	n, err := file.ReadAt(magic, 0)
	if err != nil && err != io.EOF {
		return false, err
	}
	magic = magic[:n]
	if bytes.HasPrefix(magic, []byte("\xfd7zXZ\x00")) || bytes.HasPrefix(magic, []byte("BZh")) {
		return false, nil
	}
	var source io.Reader = file
	if bytes.HasPrefix(magic, []byte("PK\x03\x04")) {
		entry := singleZipEntry(file)
		if entry == nil {
			return false, nil
		}
		defer entry.Close()
		source = entry
	}
	text := head(source)
	if bytes.HasPrefix(text, []byte{0x1f, 0x8b}) {
		if source == file {
			if _, err := file.Seek(0, io.SeekStart); err != nil {
				return false, err
			}
		} else {
			source = bytes.NewReader(text)
		}
		compressed, err := gzip.NewReader(source)
		if err != nil {
			return false, nil
		}
		text = head(compressed)
	}
	return runsPrograms(text), nil
}

// head reads as much as the file gives. The restore refuses a damaged file.
func head(source io.Reader) []byte {
	text, _ := io.ReadAll(io.LimitReader(source, scanBytes))
	return text
}

func singleZipEntry(file *os.File) io.ReadCloser {
	info, err := file.Stat()
	if err != nil {
		return nil
	}
	archive, err := zip.NewReader(file, info.Size())
	if err != nil {
		return nil
	}
	var found *zip.File
	for _, entry := range archive.File {
		if strings.HasSuffix(entry.Name, "/") {
			continue
		}
		if found != nil {
			return nil
		}
		found = entry
	}
	if found == nil || found.Flags&1 != 0 { // Bit 0 is set for an encrypted entry.
		return nil
	}
	content, err := found.Open()
	if err != nil {
		return nil
	}
	return content
}

// metaCommands are the psql commands that can run a program.
var metaCommands = regexp.MustCompile(`(?mi)(?:^|[^\\])(?:\\\\)*\\(?:!` +
	`|(?:o|out|gx?|w|write)[ \t\r\f\v][^\\\n]*\|` +
	`|copy[ \t\r\f\v][^\n]*program` +
	`|(?:setenv|e|edit|ef|ev|i|ir|include|include_relative)(?:[ \t\r\n\f\v]|$)` +
	`|(?:[^nbv \t\r\n\f\v\\]|[nbv][^ \t\r\n\f\v\\])[^ \t\r\n\f\v\\]*[ \t\r\f\v][^\\\n]*` + "`)")

// runsPrograms is containsPostgresqlProgramExecution().
func runsPrograms(sql []byte) bool {
	if bytes.HasPrefix(sql, []byte("PGDMP")) {
		return false
	}
	sql = withoutCopyData(sql)
	return metaCommands.Match(sql) || hasProgramStatement(sql)
}

func isSpace(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' }

func hasFold(text []byte, prefix string) bool {
	return len(text) >= len(prefix) && strings.EqualFold(string(text[:len(prefix)]), prefix)
}

// follow reads whitespace and then one token that hasProgramStatement() knows. at is the start of the token.
func follow(sql []byte, from int) (at int, token string) {
	at = from
	for at < len(sql) && isSpace(sql[at]) {
		at++
	}
	for _, token := range []string{"--", "/*", "program", "(", "system", "set", "reset"} {
		if hasFold(sql[at:], token) {
			return at, token
		}
	}
	return at, ""
}

// hasProgramStatement finds these tokens anywhere, also in strings and function bodies:
//
//	(from|to) SEP+ program | lo_(import|export) SEP* "(" | alter SEP+ system SEP+ (set|reset)
//
// SEP is whitespace, a block comment that ends at any later comment end, or a line comment. The text is read once:
// the scan remembers which tokens are awaited in a line comment and in a block comment.
func hasProgramStatement(sql []byte) bool {
	inLine, inBlock := map[string]bool{}, map[string]int{} // inBlock has the first offset where the comment can end.
	for at := 0; at < len(sql); {
		if strings.IndexByte("fFtTlLaA*\r\n", sql[at]) < 0 {
			at++
			continue
		}
		waiting, separated, next := map[string]bool{}, true, at+1
		switch sql[at] {
		case '\r', '\n':
			waiting, inLine = inLine, waiting
		case '*':
			if next < len(sql) && sql[next] == '/' {
				next++
				for token, from := range inBlock {
					if from <= at {
						waiting[token] = true
					}
				}
			}
		default:
			var token string
			if next, token = keyword(sql, at); token != "" {
				waiting[token], separated = true, false
			}
		}
		if len(waiting) == 0 {
			at = max(next, at+1)
			continue
		}
		for {
			start := next
			var token string
			next, token = follow(sql, start)
			if next > start {
				separated = true
				if bytes.ContainsAny(sql[start:next], "\r\n") {
					for token := range inLine {
						waiting[token] = true
					}
					clear(inLine)
				}
			}
			if token == "--" {
				for token := range waiting {
					inLine[token] = true
				}
				break
			}
			if token == "/*" {
				for token := range waiting {
					if _, known := inBlock[token]; !known {
						inBlock[token] = next + 2
					}
				}
				break
			}
			if token == "reset" {
				token, next = "set", next+len("re")
			}
			if token == "" || !waiting[token] || !separated && token != "(" {
				break
			}
			if token != "system" {
				return true
			}
			waiting, separated, next = map[string]bool{"set": true}, false, next+len(token)
		}
		at = next
	}
	return false
}

// keyword returns the end of a keyword at this place and the token that it waits for. It only counts before that token or a comment.
func keyword(sql []byte, at int) (end int, token string) {
	for _, k := range [][2]string{{"from", "program"}, {"to", "program"}, {"lo_import", "("}, {"lo_export", "("}, {"alter", "system"}} {
		if !hasFold(sql[at:], k[0]) {
			continue
		}
		end = at + len(k[0])
		start, next := follow(sql, end)
		if next == "--" || next == "/*" || next == k[1] && (start > end || next == "(") {
			return end, k[1]
		}
	}
	return at, ""
}

// lexer is the state of psql that continues on the next line: 0 at the top level, 'c' in a block comment of depth
// levels, 'q' in a string, 'd' in a quoted identifier, or '$' in a dollar quote that ends at tag.
type lexer struct {
	state byte
	depth int
	tag   []byte
}

// withoutCopyData removes the table data of COPY ... FROM stdin blocks as pg_dump writes them: rows are data, not SQL.
// When a line is unclear, it keeps the rest, so that the scan reads more, never less.
func withoutCopyData(sql []byte) []byte {
	var kept []byte
	var lex lexer
	for offset := 0; offset < len(sql); {
		end := len(sql)
		if i := bytes.IndexByte(sql[offset:], '\n'); i >= 0 {
			end = offset + i
		}
		line, top := sql[offset:end], lex.state == 0
		copies, commented, ok := lex.read(line)
		if !ok {
			return append(kept, sql[offset:]...)
		}
		offset = min(end+1, len(sql))
		kept = append(append(kept, line...), '\n')
		if copies == 0 {
			continue
		}
		if !top || copies != 1 || commented || lex.state != 0 || !bytes.HasPrefix(line, []byte("COPY ")) || !bytes.HasSuffix(line[len("COPY "):], []byte(" FROM stdin;")) {
			return append(kept, sql[offset:]...)
		}
		for offset < len(sql) {
			row, _, _ := bytes.Cut(sql[offset:], []byte("\n"))
			offset = min(offset+len(row)+1, len(sql))
			if string(row) == `\.` || string(row) == "\\.\r" {
				break
			}
		}
	}
	return kept
}

func isWord(c byte) bool {
	return c == '_' || c >= 0x80 || c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z'
}

// The commands that pg_dump writes.
var harmlessCommand = regexp.MustCompile(`^(?:connect|c|restrict|unrestrict)(?:[ \t]|$)`)

// read reads one line as psql does. It returns the number of COPY keywords at the top level and whether a comment starts
// there. ok is false when psql can read the line in another way: a backslash before a closing quote, a variable, another
// meta-command, or a byte of another encoding before a character that the lexer uses.
func (l *lexer) read(line []byte) (copies int, commented, ok bool) {
	for i := 1; i < len(line); i++ {
		if line[i-1] >= 0x80 && strings.IndexByte(`\'"$*/:-`, line[i]) >= 0 {
			return 0, false, false
		}
	}
	for at := 0; at < len(line); {
		c, rest := line[at], line[at:]
		switch l.state {
		case 'c':
			switch {
			case bytes.HasPrefix(rest, []byte("/*")):
				l.depth, at = l.depth+1, at+2
			case bytes.HasPrefix(rest, []byte("*/")):
				l.depth, at = l.depth-1, at+2
				if l.depth == 0 {
					l.state = 0
				}
			default:
				at++
			}
			continue
		case 'q':
			end := bytes.IndexByte(rest, '\'')
			if end < 0 {
				return copies, commented, true
			}
			if end > 0 && rest[end-1] == '\\' && (end-len(bytes.TrimRight(rest[:end], `\`)))%2 == 1 {
				return 0, false, false
			}
			l.state, at = 0, at+end+1
			continue
		case 'd', '$':
			tag := l.tag
			if l.state == 'd' {
				tag = []byte{'"'}
			}
			end := bytes.Index(rest, tag)
			if end < 0 {
				return copies, commented, true
			}
			l.state, at = 0, at+end+len(tag)
			continue
		}
		next := byte(0)
		if at+1 < len(line) {
			next = line[at+1]
		}
		at++
		switch {
		case c == '-' && next == '-':
			return copies, true, true
		case c == '/' && next == '*':
			commented, l.state, l.depth, at = true, 'c', 1, at+1
		case c == '\'':
			l.state = 'q'
		case c == '"':
			l.state = 'd'
		case c == '$':
			end := at
			for end < len(line) && isWord(line[end]) {
				end++
			}
			if end < len(line) && line[end] == '$' && !(line[at] >= '0' && line[at] <= '9') {
				l.state, l.tag, at = '$', slices.Clone(line[at-1:end+1]), end+1
			}
		case c == ':':
			if next == ':' {
				at++
			} else if isWord(next) || next == '\'' || next == '"' {
				return 0, false, false
			}
		case c == '\\':
			if next == ';' || next == ':' {
				at++
			} else if harmlessCommand.Match(line[at:]) && bytes.IndexByte(line[at:], '\\') < 0 {
				return copies, commented, true
			} else {
				return 0, false, false
			}
		case isWord(c) && !(c >= '0' && c <= '9'):
			start := at - 1
			for at < len(line) && (isWord(line[at]) || line[at] == '$') {
				at++
			}
			if strings.EqualFold(string(line[start:at]), "copy") {
				copies++
			}
		}
	}
	return copies, commented, true
}
