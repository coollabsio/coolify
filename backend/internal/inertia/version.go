package inertia

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/bits"
)

const (
	prime32_1 = 0x9E3779B1
	prime32_2 = 0x85EBCA77
	prime32_3 = 0xC2B2AE3D
	prime64_1 = 0x9E3779B185EBCA87
	prime64_2 = 0xC2B2AE3D27D4EB4F
	prime64_3 = 0x165667B19E3779F9
	prime64_4 = 0x85EBCA77C2B2AE63
	prime64_5 = 0x27D4EB2F165667C5
)

var secret = func() []byte {
	b, err := hex.DecodeString("b8fe6c3923a44bbe7c01812cf721ad1cded46de9839097db7240a4a4b7b3671fcb79e64eccc0e578825ad07dccff7221b8084674f743248ee03590e6813a264c" +
		"3c2852bb91c300cb88d0658b1b532ea371644897a20df94e3819ef46a9deacd8a8fa763fe39c343ff9dcbbc7c70b4f1d8a51e04bcdb45931c89f7ec9d9787364" +
		"eac5ac8334d3ebc3c581a0fffa1363eb170ddd51b7f0da49d316552629d4689e2b16be587d47a1fc8ff8b8d17ad031ce45cb3a8f95160428afd7fbcabb4b407e")
	if err != nil {
		panic(err)
	}
	return b
}()

// Version is hash_file('xxh128') of the Vite manifest, the asset version of the PHP middleware. PHP and Go must send
// the same value, or each change between them reloads the page. It covers inputs over 240 bytes, as every manifest is.
func Version(manifest []byte) (string, error) {
	if len(manifest) <= 240 {
		return "", errors.New("the Vite manifest is too short")
	}
	acc := [8]uint64{prime32_3, prime64_1, prime64_2, prime64_3, prime64_4, prime32_2, prime64_5, prime32_1}
	accumulate := func(stripe, key []byte) {
		for i := range acc {
			data := binary.LittleEndian.Uint64(stripe[8*i:])
			mixed := data ^ binary.LittleEndian.Uint64(key[8*i:])
			acc[i^1] += data
			acc[i] += (mixed & 0xffffffff) * (mixed >> 32)
		}
	}
	const block, stripes = 1024, 16
	blocks := (len(manifest) - 1) / block
	for b := range blocks {
		for s := range stripes {
			accumulate(manifest[b*block+s*64:], secret[s*8:])
		}
		for i := range acc {
			acc[i] = (acc[i] ^ acc[i]>>47 ^ binary.LittleEndian.Uint64(secret[128+8*i:])) * prime32_1
		}
	}
	rest := manifest[blocks*block:]
	for s := range (len(rest) - 1) / 64 {
		accumulate(rest[s*64:], secret[s*8:])
	}
	accumulate(manifest[len(manifest)-64:], secret[192-64-7:])
	merge := func(key []byte, start uint64) uint64 {
		for i := 0; i < 8; i += 2 {
			hi, lo := bits.Mul64(acc[i]^binary.LittleEndian.Uint64(key[8*i:]), acc[i+1]^binary.LittleEndian.Uint64(key[8*i+8:]))
			start += hi ^ lo
		}
		start = (start ^ start>>37) * 0x165667919E3779F9
		return start ^ start>>32
	}
	length := uint64(len(manifest))
	var sum [16]byte
	binary.BigEndian.PutUint64(sum[:], merge(secret[192-64-11:], ^(length*prime64_2)))
	binary.BigEndian.PutUint64(sum[8:], merge(secret[11:], length*prime64_1))
	return hex.EncodeToString(sum[:]), nil
}
