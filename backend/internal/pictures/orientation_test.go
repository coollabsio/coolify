package pictures

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	stdjpeg "image/jpeg"
	"strconv"
	"testing"
)

// withOrientation adds EXIF data after the start of a JPEG: a directory with a field that is not used, and the orientation.
func withOrientation(contents []byte, order binary.AppendByteOrder, mark string, value uint16) []byte {
	data := order.AppendUint32(order.AppendUint16([]byte("Exif\x00\x00"+mark), 42), 8)
	data = order.AppendUint16(data, 2)
	for _, field := range [][2]uint16{{0x0100, 1}, {0x0112, value}} {
		data = order.AppendUint16(order.AppendUint16(data, field[0]), 3)
		data = order.AppendUint16(order.AppendUint16(order.AppendUint32(data, 1), field[1]), 0)
	}
	data = order.AppendUint32(data, 0)
	segment := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(data)+2))
	return append(append(append([]byte{0xff, 0xd8}, segment...), data...), contents[2:]...)
}

func TestPhotoIsTurnedAsItsEXIFDataSays(t *testing.T) {
	colors := map[rune]color.NRGBA{'R': red, 'G': green, 'B': {B: 255, A: 255}, 'W': white}
	picture := image.NewNRGBA(image.Rect(0, 0, 400, 400))
	for y := range 400 {
		for x := range 400 {
			picture.SetNRGBA(x, y, colors[rune("RGBW"[y/200*2+x/200])])
		}
	}
	photo := encodeJPEG(t, picture)
	// The corners in the order top left, top right, bottom left, bottom right. The saved photo has RGBW. The EXIF standard
	// gives for each value the side where the first row and the first column of the saved photo belong.
	for value, corners := range map[uint16]string{
		0: "RGBW", // not valid
		1: "RGBW", // top, left
		2: "GRWB", // top, right
		3: "WBGR", // bottom, right
		4: "BWRG", // bottom, left
		5: "RBGW", // left, top
		6: "BRWG", // right, top
		7: "WGBR", // right, bottom
		8: "GWRB", // left, bottom
		9: "RGBW", // not valid
	} {
		for mark, order := range map[string]binary.AppendByteOrder{"MM": binary.BigEndian, "II": binary.LittleEndian} {
			t.Run(strconv.Itoa(int(value))+mark, func(t *testing.T) {
				stored, errs, err := check(t, withOrientation(photo, order, mark, value))
				if err != nil || errs.Any() {
					t.Fatalf("refused: %v %v", errs, err)
				}
				result, err := stdjpeg.Decode(bytes.NewReader(stored))
				if err != nil {
					t.Fatal(err)
				}
				for i, name := range corners {
					if got := result.At(64+i%2*128, 64+i/2*128); !near(got, colors[name]) {
						t.Errorf("corner %d: %v, want %c", i, color.RGBAModel.Convert(got), name)
					}
				}
			})
		}
	}
}

func TestCutEXIFDataKeepsThePosition(t *testing.T) {
	whole := withOrientation([]byte{0xff, 0xd8}, binary.BigEndian, "MM", 6)
	if got := orientation(whole); got != 6 {
		t.Fatalf("whole data: %d", got)
	}
	data := whole[12:]
	for size := range 8 + 2 + 12 + 10 {
		if got := exifOrientation(data[:size]); got != 1 {
			t.Errorf("%d bytes: %d", size, got)
		}
	}
	for size := 2; size < len(whole); size++ {
		if got := orientation(whole[:size]); got != 1 {
			t.Errorf("file of %d bytes: %d", size, got)
		}
	}
	far := bytes.Clone(data)
	copy(far[4:], "\xff\xff\xff\xff")
	if got := exifOrientation(far); got != 1 {
		t.Errorf("directory outside the data: %d", got)
	}
}
