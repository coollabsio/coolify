package inertia

import (
	"bytes"
	"testing"
)

// The expected values come from hash('xxh128', substr(str_repeat('Coolify {"a":1} ', 32), 0, $n)) in PHP.
func TestHash128EqualsPHPHash(t *testing.T) {
	data := bytes.Repeat([]byte(`Coolify {"a":1} `), 32)
	for size, want := range map[int]string{
		0:   "99aa06d3014798d86001c324468d497f",
		1:   "5abe4bc5963a3172616e98f5aa1c80c0",
		2:   "d362875644804c6ce6e4100bacc3c2ba",
		3:   "87e2fed2d83240cfcdb5ec4ef47e0a09",
		4:   "cc8cf1ace6e88ee094afe8a44375ec1d",
		5:   "9a2ea68db56394cc2a1e9ae202c74db6",
		8:   "4d3766375aff9355bdc6d87b88a6aad0",
		9:   "5dfc74379b860963f667124829de29dc",
		15:  "2f39227ec29eb2cf8518f04bed86a104",
		16:  "93ab7a8a33301e0f112afbd44ee43496",
		17:  "e1c29f8db4da5339e9c791908fec72f4",
		32:  "c3e63b63fd0c1e021c4090e4979d2f5d",
		33:  "14e95c90ab5861c449a98f2648335950",
		64:  "d7081adb97352bb99041b6bf1f6c5631",
		65:  "8f3d7193f2003a7e23b8b33fcf90c5a8",
		96:  "ea7ba0ded305ed365f54b3bb81febb45",
		97:  "6a7427fcaf6368d48dc0a739a3b05c23",
		128: "7d4e8c4eea759c8261d0d9d80fde9407",
		129: "c7c3942bb4612d90d96a4694de19b656",
		159: "097fa031ba4318c7b03d481ecfa7c0bc",
		160: "0b1141157d8fbfcfff8ee4f559b3317a",
		161: "d7723b508286beb7e2a626e10a294841",
		192: "01507089f5a9fb5b1eb1d394f644c77c",
		239: "f0419422372b505fd576a0ce615fde05",
		240: "79da34b30179c1154e4e0e6c08e3f518",
		241: "e15ca219a44d14784f896d48b3e4b0f2",
		400: "519ace6e4289c807b22e5b563ae7b4c0",
	} {
		if got := Hash128(data[:size]); got != want {
			t.Errorf("%d bytes: %s, want %s", size, got, want)
		}
	}
}
