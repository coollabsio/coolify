package pictures

import (
	"bytes"
	"encoding/binary"
)

type format int

const (
	unknown format = iota
	jpeg
	png
	gif
	bmp
	webp
)

func formatOf(contents []byte) format {
	starts := func(text string) bool { return bytes.HasPrefix(contents, []byte(text)) }
	switch {
	case starts("\xff\xd8\xff"):
		return jpeg
	case starts("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"):
		return png
	case starts("GIF8"):
		return gif
	case starts("BM") && len(contents) >= 26:
		return bmp
	case starts("RIFF") && len(contents) >= 12 && string(contents[8:12]) == "WEBP":
		return webp
	}
	return unknown
}

// dimensions reads the size from the header, as getimagesize() does. The pixels are not checked.
func dimensions(kind format, contents []byte) (width, height int, ok bool) {
	little, big := binary.LittleEndian, binary.BigEndian
	switch kind {
	case jpeg:
		return jpegDimensions(contents[2:])
	case png:
		if len(contents) >= 25 {
			return int(big.Uint32(contents[16:])), int(big.Uint32(contents[20:])), true
		}
	case gif:
		if len(contents) >= 11 {
			return int(little.Uint16(contents[6:])), int(little.Uint16(contents[8:])), true
		}
	case bmp:
		switch header := little.Uint32(contents[14:]); {
		case header == 12:
			return int(little.Uint16(contents[18:])), int(little.Uint16(contents[20:])), true
		case header > 12 && (header <= 64 || header == 108 || header == 124):
			// A negative height means that the first row is at the top.
			tall := int64(int32(little.Uint32(contents[22:])))
			return int(little.Uint32(contents[18:])), int(max(tall, -tall)), true
		}
	case webp:
		return webpDimensions(contents[12:])
	}
	return 0, 0, false
}

func webpDimensions(chunk []byte) (width, height int, ok bool) {
	if len(chunk) < 18 {
		return 0, 0, false
	}
	at := func(i int) int { return int(chunk[i]) }
	switch string(chunk[:4]) {
	case "VP8 ":
		return at(14) + at(15)&0x3f<<8, at(16) + at(17)&0x3f<<8, true
	case "VP8L":
		return at(9) + at(10)&0x3f<<8 + 1, at(10)>>6 + at(11)<<2 + at(12)&0xf<<10 + 1, true
	case "VP8X":
		return at(12) + at(13)<<8 + at(14)<<16 + 1, at(15) + at(16)<<8 + at(17)<<16 + 1, true
	}
	return 0, 0, false
}

// jpegDimensions reads the segments up to the first frame header.
func jpegDimensions(rest []byte) (width, height int, ok bool) {
	for {
		start := bytes.IndexByte(rest, 0xff)
		if start < 0 {
			return 0, 0, false
		}
		for rest = rest[start:]; len(rest) > 0 && rest[0] == 0xff; {
			rest = rest[1:]
		}
		if len(rest) < 3 {
			return 0, 0, false
		}
		marker, length := rest[0], int(binary.BigEndian.Uint16(rest[1:]))
		switch {
		case marker == 0xd9 || marker == 0xda || length < 2:
			return 0, 0, false
		case marker >= 0xc0 && marker <= 0xcf && marker != 0xc4 && marker != 0xc8 && marker != 0xcc:
			if len(rest) < 9 {
				return 0, 0, false
			}
			return int(binary.BigEndian.Uint16(rest[6:])), int(binary.BigEndian.Uint16(rest[4:])), true
		}
		rest = rest[min(1+length, len(rest)):]
	}
}
