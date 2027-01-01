package markdown

import "strings"

// cursor reads a line. A tab counts as the spaces up to the next multiple of four columns.
type cursor struct {
	line    string
	pos     int
	column  int
	partial bool // The tab at pos is partly read.
}

func (c *cursor) nonSpace() int {
	return len(c.line) - len(strings.TrimLeft(c.line[min(c.pos, len(c.line)):], " \t"))
}

func (c *cursor) next() byte {
	if i := c.nonSpace(); i < len(c.line) {
		return c.line[i]
	}
	return 0
}

func (c *cursor) indent() int {
	column := c.column
	for _, char := range []byte(c.line[c.pos:c.nonSpace()]) {
		if char == '\t' {
			column += 4 - column%4
		} else {
			column++
		}
	}
	return column - c.column
}

func (c *cursor) indented() bool { return c.indent() >= 4 }
func (c *cursor) blank() bool    { return c.nonSpace() == len(c.line) }

// advance moves over count characters, or over count columns.
func (c *cursor) advance(count int, columns bool) {
	for count > 0 && c.pos < len(c.line) {
		if c.line[c.pos] == '\t' {
			width := 4 - c.column%4
			if columns && width > count {
				c.partial = true
				c.column += count
				return
			}
			c.column += width
			if columns {
				count -= width
			} else {
				count--
			}
		} else {
			c.column++
			count--
		}
		c.partial = false
		c.pos++
	}
}

func (c *cursor) space() bool {
	if c.pos < len(c.line) && (c.line[c.pos] == ' ' || c.line[c.pos] == '\t') {
		c.advance(1, true)
		return true
	}
	return false
}

func (c *cursor) skipSpace() {
	if to := c.nonSpace(); to != c.pos {
		c.advance(to-c.pos, false)
		c.partial = false
	}
}

func (c *cursor) skipQuoteMarker() {
	c.skipSpace()
	c.advance(1, false)
	c.space()
}

func (c *cursor) rest() string {
	if c.pos >= len(c.line) {
		return ""
	}
	if c.partial {
		return strings.Repeat(" ", 4-c.column%4) + c.line[c.pos+1:]
	}
	return c.line[c.pos:]
}
