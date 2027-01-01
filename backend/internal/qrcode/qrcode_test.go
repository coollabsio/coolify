package qrcode

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"
)

// testdata/bacon.txt has the length of a text and the SHA-256 of the SVG that BaconQrCode made of it, for each version.
func TestTheSVGIsTheOneOfBaconQrCode(t *testing.T) {
	raw, err := os.ReadFile("testdata/bacon.txt")
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("otpauth://totp/Coolify:me@x.y?secret=JBSWY3DPEHPK3PXP&digits=6#", 50)
	for line := range strings.Lines(string(raw)) {
		var length int
		var want string
		if _, err := fmt.Sscan(line, &length, &want); err != nil {
			t.Fatal(err)
		}
		svg, err := SVG(long[:length])
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprintf("%x", sha256.Sum256([]byte(svg))); got != want {
			t.Errorf("%d bytes: another image", length)
		}
	}
	if _, err := SVG(long[:2954]); err == nil {
		t.Error("a text that fits in no code gave an image")
	}
}
