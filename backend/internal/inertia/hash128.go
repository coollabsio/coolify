package inertia

import (
	"encoding/binary"
	"fmt"
	"math/bits"
)

// Hash128 is hash('xxh128', $data).
func Hash128(data []byte) string {
	if len(data) > 240 {
		hash, _ := Version(data) // It only refuses short data.
		return hash
	}
	low, high := shortHash(data)
	return fmt.Sprintf("%016x%016x", high, low)
}

func word(b []byte, at int) uint64 { return binary.LittleEndian.Uint64(b[at:]) }

func half(b []byte, at int) uint64 { return uint64(binary.LittleEndian.Uint32(b[at:])) }

func avalanche64(h uint64) uint64 {
	h = (h ^ h>>33) * prime64_2
	h = (h ^ h>>29) * prime64_3
	return h ^ h>>32
}

func avalanche(h uint64) uint64 {
	h = (h ^ h>>37) * 0x165667919E3779F9
	return h ^ h>>32
}

// shortHash is XXH3_128bits() without a seed for at most 240 bytes.
func shortHash(data []byte) (low, high uint64) {
	size := len(data)
	switch {
	case size == 0:
		return avalanche64(word(secret, 64) ^ word(secret, 72)), avalanche64(word(secret, 80) ^ word(secret, 88))
	case size <= 3:
		mixed := uint32(data[0])<<16 | uint32(data[size>>1])<<24 | uint32(data[size-1]) | uint32(size)<<8
		turned := bits.RotateLeft32(bits.ReverseBytes32(mixed), 13)
		return avalanche64(uint64(mixed) ^ half(secret, 0) ^ half(secret, 4)), avalanche64(uint64(turned) ^ half(secret, 8) ^ half(secret, 12))
	case size <= 8:
		keyed := (half(data, 0) + half(data, size-4)<<32) ^ word(secret, 16) ^ word(secret, 24)
		high, low = bits.Mul64(keyed, prime64_1+uint64(size)<<2)
		high += low << 1
		low ^= high >> 3
		low = (low ^ low>>35) * 0x9FB21C651E98DF25
		return low ^ low>>28, avalanche(high)
	case size <= 16:
		first, last := word(data, 0), word(data, size-8)
		upper, lower := bits.Mul64(first^last^word(secret, 32)^word(secret, 40), prime64_1)
		lower += uint64(size-1) << 54
		last ^= word(secret, 48) ^ word(secret, 56)
		upper += last + (last&0xffffffff)*(prime32_2-1)
		lower ^= bits.ReverseBytes64(upper)
		high, low = bits.Mul64(lower, prime64_2)
		return avalanche(low), avalanche(high + upper*prime64_2)
	}
	fold := func(at, key int, seed uint64) uint64 {
		upper, lower := bits.Mul64(word(data, at)^(word(secret, key)+seed), word(data, at+8)^(word(secret, key+8)-seed))
		return upper ^ lower
	}
	low = uint64(size) * prime64_1
	mix := func(a, b, key int, seed uint64) {
		low = (low + fold(a, key, seed)) ^ (word(data, b) + word(data, b+8))
		high = (high + fold(b, key+16, seed)) ^ (word(data, a) + word(data, a+8))
	}
	if size <= 128 {
		for i := (size - 1) / 32; i >= 0; i-- {
			mix(16*i, size-16*(i+1), 32*i, 0)
		}
	} else {
		for at := 0; at < 128; at += 32 {
			mix(at, at+16, at, 0)
		}
		low, high = avalanche(low), avalanche(high)
		for at := 128; at+32 <= size; at += 32 {
			mix(at, at+16, 3+at-128, 0)
		}
		mix(size-16, size-32, 136-17-16, 0)
	}
	return avalanche(low + high), -avalanche(low*prime64_1 + high*prime64_4 + uint64(size)*prime64_2)
}
