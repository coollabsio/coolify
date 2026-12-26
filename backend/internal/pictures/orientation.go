package pictures

import (
	"bytes"
	"encoding/binary"
	"image"
)

// orientation reads from the EXIF data how a JPEG must be turned to show it: 1 (as it is) to 8. A camera saves the picture
// as its sensor sees it, and notes the position in this field.
func orientation(contents []byte) int {
	for rest := contents[2:]; len(rest) >= 4 && rest[0] == 0xff && rest[1] != 0xda; {
		length := int(binary.BigEndian.Uint16(rest[2:]))
		if length < 2 || len(rest) < 2+length {
			break
		}
		if data, ok := bytes.CutPrefix(rest[4:2+length], []byte("Exif\x00\x00")); ok && rest[1] == 0xe1 {
			return exifOrientation(data)
		}
		rest = rest[2+length:]
	}
	return 1
}

// exifOrientation reads the orientation field (0x0112, a short) of the first directory.
func exifOrientation(data []byte) int {
	if len(data) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if data[0] == 'I' {
		order = binary.LittleEndian
	}
	start := int64(order.Uint32(data[4:]))
	if start+2 > int64(len(data)) {
		return 1
	}
	fields := data[start+2:]
	for range order.Uint16(data[start:]) {
		if len(fields) < 12 {
			break
		}
		if order.Uint16(fields) == 0x0112 {
			if value := int(order.Uint16(fields[8:])); value >= 1 && value <= 8 {
				return value
			}
			break
		}
		fields = fields[12:]
	}
	return 1
}

// turn returns the square picture in the position that the orientation asks for.
func turn(picture *image.RGBA, orientation int) *image.RGBA {
	if orientation == 1 {
		return picture
	}
	turned := image.NewRGBA(picture.Bounds())
	last := picture.Bounds().Dx() - 1
	for y := range last + 1 {
		for x := range last + 1 {
			fromX, fromY := x, y
			switch orientation {
			case 2:
				fromX = last - x
			case 3:
				fromX, fromY = last-x, last-y
			case 4:
				fromY = last - y
			case 5:
				fromX, fromY = y, x
			case 6:
				fromX, fromY = y, last-x
			case 7:
				fromX, fromY = last-y, last-x
			case 8:
				fromX, fromY = last-y, x
			}
			turned.SetRGBA(x, y, picture.RGBAAt(fromX, fromY))
		}
	}
	return turned
}
