package pictures

import (
	"bytes"
	"image"
	"image/color"
	stdjpeg "image/jpeg"
	stdpng "image/png"
	"os"
	"path/filepath"
	"testing"

	"app/internal/apiwrite"
)

// The wide pictures have 90x30 pixels: the left and the right third are red. The upper half of the center is green, and the
// lower half is transparent, or white in a JPEG and in wide-opaque.webp.
var (
	red    = color.NRGBA{R: 255, A: 255}
	green  = color.NRGBA{G: 128, A: 255}
	white  = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	hidden = color.NRGBA{}
)

func wide(width, height int, below color.NRGBA) image.Image {
	picture := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			pixel := red
			if x >= width/3 && x < width*2/3 {
				pixel = green
				if y >= height/2 {
					pixel = below
				}
			}
			picture.SetNRGBA(x, y, pixel)
		}
	}
	return picture
}

func encodePNG(t *testing.T, picture image.Image) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := stdpng.Encode(&out, picture); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func encodeJPEG(t *testing.T, picture image.Image) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := stdjpeg.Encode(&out, picture, &stdjpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return contents
}

func check(t *testing.T, contents []byte) ([]byte, *apiwrite.Errors, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "upload")
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	return Check("avatar", &apiwrite.File{Path: path, Size: int64(len(contents)), Name: "a.png"})
}

func near(got color.Color, want color.NRGBA) bool {
	r, g, b, _ := got.RGBA()
	for _, pair := range [][2]int{{int(r >> 8), int(want.R)}, {int(g >> 8), int(want.G)}, {int(b >> 8), int(want.B)}} {
		if max(pair[0]-pair[1], pair[1]-pair[0]) > 6 {
			return false
		}
	}
	return true
}

func TestPictureBecomesASquareJPEGOnWhite(t *testing.T) {
	for name, contents := range map[string][]byte{
		"png":           encodePNG(t, wide(90, 30, hidden)),
		"large png":     encodePNG(t, wide(1500, 500, hidden)),
		"large jpeg":    encodeJPEG(t, wide(900, 300, white)),
		"lossless webp": fixture(t, "wide.webp"),
		"lossy webp":    fixture(t, "wide-lossy.webp"),
		"opaque webp":   fixture(t, "wide-opaque.webp"),
	} {
		t.Run(name, func(t *testing.T) {
			stored, errs, err := check(t, contents)
			if err != nil || errs.Any() {
				t.Fatalf("refused: %v %v", errs, err)
			}
			picture, err := stdjpeg.Decode(bytes.NewReader(stored))
			if err != nil {
				t.Fatal(err)
			}
			if size := picture.Bounds().Size(); size != image.Pt(256, 256) {
				t.Fatalf("size %v", size)
			}
			for _, x := range []int{20, 128, 235} {
				if top, bottom := picture.At(x, 60), picture.At(x, 200); !near(top, green) || !near(bottom, white) {
					t.Errorf("column %d: top %v, bottom %v", x, color.RGBAModel.Convert(top), color.RGBAModel.Convert(bottom))
				}
			}
		})
	}
}

func TestTallPictureKeepsItsCenter(t *testing.T) {
	picture := image.NewNRGBA(image.Rect(0, 0, 100, 300))
	for y := range 300 {
		for x := range 100 {
			pixel := red
			if y >= 100 && y < 200 {
				pixel = green
			}
			picture.SetNRGBA(x, y, pixel)
		}
	}
	stored, _, err := check(t, encodePNG(t, picture))
	if err != nil {
		t.Fatal(err)
	}
	result, err := stdjpeg.Decode(bytes.NewReader(stored))
	if err != nil {
		t.Fatal(err)
	}
	for _, y := range []int{20, 235} {
		if !near(result.At(128, y), green) {
			t.Errorf("row %d: %v", y, result.At(128, y))
		}
	}
}

func TestSmallJPEGIsStoredAsItIs(t *testing.T) {
	contents := encodeJPEG(t, wide(256, 200, white))
	if stored, _, err := check(t, contents); err != nil || !bytes.Equal(stored, contents) {
		t.Fatalf("changed: %v", err)
	}
}

func TestBrokenPictureIsRefused(t *testing.T) {
	for name, contents := range map[string][]byte{
		"png":  encodePNG(t, wide(90, 30, hidden))[:60],
		"jpeg": encodeJPEG(t, wide(900, 300, white))[:700],
		"webp": fixture(t, "wide.webp")[:40],
	} {
		t.Run(name, func(t *testing.T) {
			if stored, errs, err := check(t, contents); err != unreadable || errs.Any() || stored != nil {
				t.Fatalf("got %d bytes, %v, %v", len(stored), errs, err)
			}
		})
	}
}
