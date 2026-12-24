// Package qrcode draws a QR code like BaconQrCode, which Fortify uses for the two-factor setup. The SVG is equal byte for byte.
package qrcode

import (
	"errors"
	"math"
	"math/bits"
	"strconv"
	"strings"

	"app/internal/phpvalue"
)

// The codewords, the error correction codewords and the blocks of each version at level L.
var versions = [40]struct{ total, ec, blocks int }{
	{26, 7, 1}, {44, 10, 1}, {70, 15, 1}, {100, 20, 1}, {134, 26, 1}, {172, 36, 2}, {196, 40, 2}, {242, 48, 2}, {292, 60, 2}, {346, 72, 4},
	{404, 80, 4}, {466, 96, 4}, {532, 104, 4}, {581, 120, 4}, {655, 132, 6}, {733, 144, 6}, {815, 168, 6}, {901, 180, 6}, {991, 196, 7}, {1085, 224, 8},
	{1156, 224, 8}, {1258, 252, 9}, {1364, 270, 9}, {1474, 300, 10}, {1588, 312, 12}, {1706, 336, 12}, {1828, 360, 12}, {1921, 390, 13}, {2051, 420, 14}, {2185, 450, 15},
	{2323, 480, 16}, {2465, 510, 17}, {2611, 540, 18}, {2761, 570, 19}, {2876, 570, 19}, {3034, 600, 20}, {3196, 630, 21}, {3362, 660, 22}, {3532, 720, 24}, {3706, 750, 25},
}

var alignments = [40][]int{
	{}, {6, 18}, {6, 22}, {6, 26}, {6, 30}, {6, 34}, {6, 22, 38}, {6, 24, 42}, {6, 26, 46}, {6, 28, 50}, {6, 30, 54}, {6, 32, 58}, {6, 34, 62}, {6, 26, 46, 66}, {6, 26, 48, 70}, {6, 26, 50, 74}, {6, 30, 54, 78}, {6, 30, 56, 82}, {6, 30, 58, 86}, {6, 34, 62, 90}, {6, 28, 50, 72, 94}, {6, 26, 50, 74, 98}, {6, 30, 54, 78, 102}, {6, 28, 54, 80, 106}, {6, 32, 58, 84, 110}, {6, 30, 58, 86, 114}, {6, 34, 62, 90, 118}, {6, 26, 50, 74, 98, 122}, {6, 30, 54, 78, 102, 126}, {6, 26, 52, 78, 104, 130}, {6, 30, 56, 82, 108, 134}, {6, 34, 60, 86, 112, 138}, {6, 30, 58, 86, 114, 142}, {6, 34, 62, 90, 118, 146}, {6, 30, 54, 78, 102, 126, 150}, {6, 24, 50, 76, 102, 128, 154}, {6, 28, 54, 80, 106, 132, 158}, {6, 32, 58, 84, 110, 136, 162}, {6, 26, 54, 82, 110, 138, 166}, {6, 30, 58, 86, 114, 142, 170},
}

type bitList []bool

func (b *bitList) add(value uint32, count int) {
	for i := count - 1; i >= 0; i-- {
		*b = append(*b, value>>i&1 == 1)
	}
}

// matrix has -1 for a cell that is not set.
type matrix struct {
	size  int
	cells []int8
}

func newMatrix(size int, value int8) *matrix {
	m := &matrix{size, make([]int8, size*size)}
	for i := range m.cells {
		m.cells[i] = value
	}
	return m
}

func (m *matrix) at(x, y int) int8 { return m.cells[y*m.size+x] }

func (m *matrix) set(x, y int, dark bool) {
	m.cells[y*m.size+x] = 0
	if dark {
		m.cells[y*m.size+x] = 1
	}
}

// encode puts bytes into the smallest code. It uses the byte mode, so the text needs a character that is not in the
// alphanumeric set, as each otpauth:// URL has.
func encode(text string) (*matrix, error) {
	number := 0
	for i, v := range versions {
		if v.total-v.ec >= (4+countBits(i+1)+8*len(text)+8)/8 {
			number = i + 1
			break
		}
	}
	if number == 0 {
		return nil, errors.New("the text is too long for a QR code")
	}
	v := versions[number-1]
	capacity := 8 * (v.total - v.ec)
	var data bitList
	data.add(4, 4)
	data.add(uint32(len(text)), countBits(number))
	for i := range len(text) {
		data.add(uint32(text[i]), 8)
	}
	for i := 0; i < 4 && len(data) < capacity; i++ {
		data = append(data, false)
	}
	for len(data)%8 != 0 {
		data = append(data, false)
	}
	for i := 0; len(data) < capacity; i++ {
		data.add([]uint32{0xec, 0x11}[i%2], 8)
	}
	stream := interleave(data, v.total, v.ec, v.blocks)
	var best *matrix
	lowest := math.MaxInt
	for mask := range 8 {
		m := build(stream, number, mask)
		if penalty := m.penalty(); penalty < lowest {
			best, lowest = m, penalty
		}
	}
	return best, nil
}

func countBits(version int) int {
	if version < 10 {
		return 8
	}
	return 16
}

func interleave(data bitList, total, ec, blocks int) bitList {
	raw := make([]byte, len(data)/8)
	for i, bit := range data {
		if bit {
			raw[i/8] |= 0x80 >> (i % 8)
		}
	}
	long := total % blocks // The last blocks have one more byte.
	size, check := len(raw)/blocks, ec/blocks
	var parts, checks [][]byte
	for i := range blocks {
		n := size
		if i >= blocks-long {
			n++
		}
		parts, checks = append(parts, raw[:n]), append(checks, reedSolomon(raw[:n], check))
		raw = raw[n:]
	}
	var out bitList
	for _, list := range [][][]byte{parts, checks} {
		for i := range len(list[len(list)-1]) {
			for _, part := range list {
				if i < len(part) {
					out.add(uint32(part[i]), 8)
				}
			}
		}
	}
	return out
}

func multiply(a, b byte) byte {
	var out byte
	for ; b != 0; b >>= 1 {
		if b&1 == 1 {
			out ^= a
		}
		carry := a&0x80 != 0
		a <<= 1
		if carry {
			a ^= 0x1d
		}
	}
	return out
}

func reedSolomon(data []byte, count int) []byte {
	generator := make([]byte, count) // Without the leading 1.
	generator[count-1] = 1
	root := byte(1)
	for range count {
		for i := range generator {
			generator[i] = multiply(generator[i], root)
			if i+1 < count {
				generator[i] ^= generator[i+1]
			}
		}
		root = multiply(root, 2)
	}
	out := make([]byte, count)
	for _, value := range data {
		factor := value ^ out[0]
		copy(out, out[1:])
		out[count-1] = 0
		for i := range out {
			out[i] ^= multiply(generator[i], factor)
		}
	}
	return out
}

func bch(value, polynomial uint32) uint32 {
	length := bits.Len32(polynomial)
	value <<= length - 1
	for bits.Len32(value) >= length {
		value ^= polynomial << (bits.Len32(value) - length)
	}
	return value
}

func build(data bitList, version, mask int) *matrix {
	size := 17 + 4*version
	m := newMatrix(size, -1)
	for _, corner := range [][2]int{{0, 0}, {size - 7, 0}, {0, size - 7}} {
		for y := -1; y <= 7; y++ {
			for x := -1; x <= 7; x++ {
				if cx, cy := corner[0]+x, corner[1]+y; cx >= 0 && cy >= 0 && cx < size && cy < size {
					ring := max(abs(x-3), abs(y-3))
					m.set(cx, cy, ring == 3 || ring < 2)
				}
			}
		}
	}
	m.set(8, size-8, true)
	for _, cy := range alignments[version-1] {
		for _, cx := range alignments[version-1] {
			if m.at(cx, cy) != -1 {
				continue
			}
			for y := -2; y <= 2; y++ {
				for x := -2; x <= 2; x++ {
					m.set(cx+x, cy+y, max(abs(x), abs(y)) != 1)
				}
			}
		}
	}
	for i := 8; i < size-8; i++ {
		if m.at(i, 6) == -1 {
			m.set(i, 6, i%2 == 0)
		}
		if m.at(6, i) == -1 {
			m.set(6, i, i%2 == 0)
		}
	}
	kind := uint32(1<<3 | mask) // Level L has the bits 01.
	kind = (kind<<10 | bch(kind, 0x537)) ^ 0x5412
	for i := range 15 {
		dark := kind>>i&1 == 1
		switch {
		case i < 6:
			m.set(8, i, dark)
		case i < 8:
			m.set(8, i+1, dark)
		case i == 8:
			m.set(7, 8, dark)
		default:
			m.set(14-i, 8, dark)
		}
		if i < 8 {
			m.set(size-1-i, 8, dark)
		} else {
			m.set(8, size-15+i, dark)
		}
	}
	if version >= 7 {
		info := uint32(version)<<12 | bch(uint32(version), 0x1f25)
		for i := range 18 {
			dark := info>>i&1 == 1
			m.set(i/3, size-11+i%3, dark)
			m.set(size-11+i%3, i/3, dark)
		}
	}
	next, up := 0, true
	for x := size - 1; x > 0; x -= 2 {
		if x == 6 {
			x--
		}
		for i := range size {
			y := i
			if up {
				y = size - 1 - i
			}
			for _, column := range []int{x, x - 1} {
				if m.at(column, y) != -1 {
					continue
				}
				dark := next < len(data) && data[next]
				next++
				m.set(column, y, dark != masked(mask, column, y))
			}
		}
		up = !up
	}
	return m
}

func abs(n int) int { return max(n, -n) }

func masked(mask, x, y int) bool {
	switch mask {
	case 0:
		return (x+y)%2 == 0
	case 1:
		return y%2 == 0
	case 2:
		return x%3 == 0
	case 3:
		return (x+y)%3 == 0
	case 4:
		return (y/2+x/3)%2 == 0
	case 5:
		return x*y%2+x*y%3 == 0
	case 6:
		return (x*y%2+x*y%3)%2 == 0
	}
	return ((x+y)%2+x*y%3)%2 == 0
}

func (m *matrix) penalty() int {
	total, dark := 0, 0
	for _, turned := range []bool{false, true} {
		cell := func(i, j int) int8 {
			if j < 0 || j >= m.size {
				return -1
			}
			if turned {
				return m.at(i, j)
			}
			return m.at(j, i)
		}
		for i := range m.size {
			run := 0
			for j := range m.size + 1 {
				if j > 0 && cell(i, j) == cell(i, j-1) {
					run++
					continue
				}
				if run >= 5 {
					total += run - 2
				}
				run = 1
			}
			light := func(from int) bool {
				return cell(i, from) == 0 && cell(i, from+1) == 0 && cell(i, from+2) == 0 && cell(i, from+3) == 0
			}
			for j := range m.size - 6 {
				if cell(i, j) == 1 && cell(i, j+1) == 0 && cell(i, j+2) == 1 && cell(i, j+3) == 1 && cell(i, j+4) == 1 && cell(i, j+5) == 0 && cell(i, j+6) == 1 &&
					(light(j+7) || light(j-4)) {
					total += 40
				}
			}
		}
	}
	for y := range m.size {
		for x := range m.size {
			if m.at(x, y) == 1 {
				dark++
			}
			if x+1 < m.size && y+1 < m.size && m.at(x, y) == m.at(x+1, y) && m.at(x, y) == m.at(x, y+1) && m.at(x, y) == m.at(x+1, y+1) {
				total += 3
			}
		}
	}
	return total + 10*int(math.Abs(float64(dark)/float64(len(m.cells))-0.5)*20)
}

type point struct{ x, y float64 }

// outlines follows the edges of the dark areas. An area with a hole gives two outlines.
func (m *matrix) outlines() [][]point {
	left := &matrix{m.size, append([]int8{}, m.cells...)}
	dark := func(x, y int) bool { return x >= 0 && y >= 0 && x < m.size && y < m.size && left.at(x, y) == 1 }
	var out [][]point
	for i := 0; i < len(left.cells); i++ {
		if left.cells[i] != 1 {
			continue
		}
		startX, startY := i%m.size, i/m.size
		x, y, dx, dy, right := startX, startY, 0, 1, 0
		var walked [][2]int
		for {
			walked, right = append(walked, [2]int{x, y}), max(right, x)
			x, y = x+dx, y+dy
			if x == startX && y == startY {
				break
			}
			onLeft, onRight := dark(x+(dx+dy-1)/2, y+(dy-dx-1)/2), dark(x+(dx-dy-1)/2, y+(dy+dx-1)/2)
			if onRight {
				dx, dy = -dy, dx
			} else if !onLeft {
				dx, dy = dy, -dx
			}
		}
		last := walked[0][1]
		var corners []point
		for n, at := range walked {
			if at[1] != last {
				for column := at[0]; column < right; column++ {
					row := min(last, at[1])
					left.set(column, row, !dark(column, row))
				}
				last = at[1]
			}
			before, after := walked[(n+len(walked)-1)%len(walked)], walked[(n+1)%len(walked)]
			if (before[0] != at[0] || after[0] != at[0]) && (before[1] != at[1] || after[1] != at[1]) {
				corners = append(corners, point{float64(at[0]), float64(at[1])})
			}
		}
		out = append(out, corners)
		i-- // The cell can still be dark.
	}
	return out
}

func number(value float64) string {
	return strconv.FormatFloat(phpvalue.Round(value, 3), 'f', -1, 64)
}

// SVG draws the code in dark gray on white, 192 pixels wide and without a margin.
func SVG(text string) (string, error) {
	m, err := encode(text)
	if err != nil {
		return "", err
	}
	var path strings.Builder
	draw := func(outlines [][]point, turn func(point) point) {
		for _, corners := range outlines {
			for i, at := range corners {
				if turn != nil {
					at = turn(at)
				}
				path.WriteString(map[bool]string{true: "M", false: "L"}[i == 0] + number(at.x) + " " + number(at.y))
			}
			path.WriteString("Z")
		}
	}
	size := m.size
	for y := range 7 {
		for x := range 7 {
			m.set(x, y, false)
			m.set(size-7+x, y, false)
			m.set(x, size-7+y, false)
		}
	}
	draw(m.outlines(), nil)
	ring, center := newMatrix(7, 0), newMatrix(3, 1)
	for i := range 7 {
		ring.set(i, 0, true)
		ring.set(i, 6, true)
		ring.set(0, i, true)
		ring.set(6, i, true)
	}
	far := float64(size) - 3.5
	for _, eye := range []struct{ x, y, degrees float64 }{{3.5, 3.5, 0}, {far, 3.5, 90}, {3.5, far, -90}} {
		sin, cos := math.Sincos(eye.degrees * math.Pi / 180)
		for _, part := range []struct {
			*matrix
			half float64
		}{{ring, 3.5}, {center, 1.5}} {
			draw(part.outlines(), func(p point) point {
				x, y := p.x-part.half, p.y-part.half
				return point{x*cos - y*sin + eye.x, x*sin + y*cos + eye.y}
			})
		}
	}
	return `<svg xmlns="http://www.w3.org/2000/svg" version="1.1" width="192" height="192" viewBox="0 0 192 192"><rect x="0" y="0" width="192" height="192" fill="#ffffff"/>` +
		`<g transform="scale(` + number(192/float64(size)) + `)"><g transform="translate(0,0)"><path fill-rule="evenodd" d="` + path.String() + `" fill="#2d3748"/></g></g></svg>`, nil
}
