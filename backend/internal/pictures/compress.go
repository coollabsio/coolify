package pictures

import (
	"bytes"
	"image"
	"image/color"
	stdjpeg "image/jpeg"
	stdpng "image/png"
	"io"
	"sync"

	"golang.org/x/image/draw"
	stdwebp "golang.org/x/image/webp"
)

const (
	unreadable = Text("Unable to read the uploaded profile picture.")
	quality    = 80
)

// decoding lets one picture at a time use memory: 6000x6000 pixels with 16 bits per channel need 288 MB.
var decoding sync.Mutex

// compress returns the picture that is stored: a small JPEG as it is, and otherwise the center square of the picture as a
// JPEG of 256x256 pixels on white. The browser sends a small JPEG, so only other clients need the conversion.
func compress(contents []byte) ([]byte, error) {
	kind := formatOf(contents)
	width, height, ok := dimensions(kind, contents)
	if ok && kind == jpeg && width <= pictureSize && height <= pictureSize {
		return contents, nil
	}
	decoding.Lock()
	defer decoding.Unlock()
	source, err := decode(kind, contents)
	if err != nil {
		return nil, err
	}
	bounds := source.Bounds()
	side := min(bounds.Dx(), bounds.Dy())
	corner := bounds.Min.Add(image.Pt((bounds.Dx()-side)/2, (bounds.Dy()-side)/2))
	target := image.NewRGBA(image.Rect(0, 0, pictureSize, pictureSize))
	draw.Draw(target, target.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(target, target.Bounds(), source, image.Rectangle{Min: corner, Max: corner.Add(image.Pt(side, side))}, draw.Over, nil)
	if kind == jpeg {
		target = turn(target, orientation(contents))
	}
	var out bytes.Buffer
	if err := stdjpeg.Encode(&out, target, &stdjpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// decode reads the pixels. The decoder must see the size that Check allows before it reserves memory for them.
func decode(kind format, contents []byte) (image.Image, error) {
	var readConfig func(io.Reader) (image.Config, error)
	var read func(io.Reader) (image.Image, error)
	switch kind {
	case jpeg:
		readConfig, read = stdjpeg.DecodeConfig, stdjpeg.Decode
	case png:
		readConfig, read = stdpng.DecodeConfig, stdpng.Decode
	case webp:
		readConfig, read = stdwebp.DecodeConfig, stdwebp.Decode
	default:
		return nil, unreadable
	}
	config, err := readConfig(bytes.NewReader(contents))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > mostPixels || config.Height > mostPixels {
		return nil, unreadable
	}
	source, err := read(bytes.NewReader(contents))
	if err != nil {
		return nil, unreadable
	}
	if kind == webp {
		switch lossy := source.(type) {
		case *image.YCbCr:
			widenRange(lossy)
		case *image.NYCbCrA:
			widenRange(&lossy.YCbCr)
		}
	}
	return source, nil
}

// widenRange corrects the colors of a lossy WebP. Its brightness goes from 16 to 235 and its colors from 16 to 240, but
// image.YCbCr uses 0 to 255. Without the correction, white becomes gray.
func widenRange(picture *image.YCbCr) {
	var brightness, colors [256]uint8
	for i := range 256 {
		brightness[i] = uint8(min(max((float64(i)-16)*255/219+0.5, 0), 255))
		colors[i] = uint8(min(max((float64(i)-128)*255/224+128.5, 0), 255))
	}
	for i, value := range picture.Y {
		picture.Y[i] = brightness[value]
	}
	for i := range picture.Cb {
		picture.Cb[i], picture.Cr[i] = colors[picture.Cb[i]], colors[picture.Cr[i]]
	}
}
