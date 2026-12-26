// Package sshkeys reads, checks and makes SSH private keys, as PrivateKey does.
package sshkeys

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"math/big"
	"regexp"
	"strings"

	"golang.org/x/crypto/ssh"
)

const (
	unreadable    = "Error loading private key"
	minStrongBits = 3072
	mldsa         = "ssh-mldsa44-ed25519"
	dsaName       = "ssh-dss"
)

// details holds what PHP derives from a private key. An unreadable key has no
// type and no size.
type details struct {
	Public string
	Kind   *string
	Bits   *int
	Weak   bool
}

func describe(kind string, bits int, public []byte, name string) details {
	d := details{Kind: &kind, Public: name + " " + base64.StdEncoding.EncodeToString(public)}
	if name != mldsa {
		d.Public += " " // phpseclib separates the empty comment.
	}
	if bits > 0 {
		d.Bits = &bits
	}
	d.Weak = kind == "dsa" || (kind == "rsa" && bits < minStrongBits)
	return d
}

var pemNoise = regexp.MustCompile(`-----[^-]+-----|\s+`)

// Inspect reads PEM and OpenSSH keys. New keys must use one of these formats.
func Inspect(private string) details {
	broken := details{Public: unreadable}
	if strings.Contains(private, "BEGIN SSH2 PUBLIC KEY") {
		return broken
	}
	raw, _ := base64.StdEncoding.DecodeString(pemNoise.ReplaceAllString(private, ""))
	container, isOpenSSH := publicBlob(raw)
	if isOpenSSH {
		switch name, fields := splitBlob(container); {
		case strings.HasPrefix(name, mldsa):
			return describe(mldsa[len("ssh-"):], 0, container, mldsa)
		case name == dsaName && len(fields) == 4:
			return describe("dsa", new(big.Int).SetBytes(fields[0]).BitLen(), container, name)
		}
	}
	block, _ := pem.Decode([]byte(strings.TrimSpace(private) + "\n"))
	if block == nil {
		return broken
	}
	if numbers := dsaNumbers(block); numbers != nil {
		return describe("dsa", numbers[0].BitLen(), ssh.Marshal(struct {
			Name       string
			P, Q, G, Y *big.Int
		}{dsaName, numbers[0], numbers[1], numbers[2], numbers[3]}), dsaName)
	}
	key, err := ssh.ParseRawPrivateKey(pem.EncodeToMemory(block))
	if err != nil {
		return broken
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return broken
	}
	public := signer.PublicKey()
	kind, bits := "", 0
	switch key := key.(type) {
	case *rsa.PrivateKey:
		kind, bits = "rsa", key.N.BitLen()
	case *ecdsa.PrivateKey:
		kind, bits = "ecdsa", key.Curve.Params().BitSize
	case ed25519.PrivateKey, *ed25519.PrivateKey:
		kind, bits = "ed25519", 256
	default:
		return broken
	}
	return describe(kind, bits, public.Marshal(), public.Type())
}

// publicBlob returns the public key of an unencrypted OpenSSH container with
// one key. It needs no support for the key algorithm.
func publicBlob(raw []byte) ([]byte, bool) {
	const header = "openssh-key-v1\x00\x00\x00\x00\x04none\x00\x00\x00\x04none\x00\x00\x00\x00\x00\x00\x00\x01"
	rest, ok := bytes.CutPrefix(raw, []byte(header))
	if !ok {
		return nil, false
	}
	blob, _, ok := cutField(rest)
	return blob, ok
}

func cutField(raw []byte) ([]byte, []byte, bool) {
	if len(raw) < 4 {
		return nil, nil, false
	}
	size := uint64(binary.BigEndian.Uint32(raw))
	if raw = raw[4:]; size > uint64(len(raw)) {
		return nil, nil, false
	}
	return raw[:size], raw[size:], true
}

func splitBlob(blob []byte) (string, [][]byte) {
	name, rest, ok := cutField(blob)
	var fields [][]byte
	for ok && len(rest) > 0 {
		var field []byte
		if field, rest, ok = cutField(rest); ok {
			fields = append(fields, field)
		}
	}
	return string(name), fields
}

var dsaOID = asn1.ObjectIdentifier{1, 2, 840, 10040, 4, 1}

// dsaNumbers returns p, q, g and y. The Go libraries no longer load DSA keys,
// and old installations must still see that such a key is weak.
func dsaNumbers(block *pem.Block) []*big.Int {
	switch block.Type {
	case "DSA PRIVATE KEY":
		var key struct {
			Version       int
			P, Q, G, Y, X *big.Int
		}
		if _, err := asn1.Unmarshal(block.Bytes, &key); err == nil {
			return []*big.Int{key.P, key.Q, key.G, key.Y}
		}
	case "PRIVATE KEY":
		var key struct {
			Version   int
			Algorithm struct {
				ID         asn1.ObjectIdentifier
				Parameters struct{ P, Q, G *big.Int }
			}
			Key []byte
		}
		var x *big.Int
		if _, err := asn1.Unmarshal(block.Bytes, &key); err != nil || !key.Algorithm.ID.Equal(dsaOID) {
			return nil
		}
		if _, err := asn1.Unmarshal(key.Key, &x); err == nil && key.Algorithm.Parameters.P.Sign() > 0 {
			group := key.Algorithm.Parameters
			return []*big.Int{group.P, group.Q, group.G, new(big.Int).Exp(group.G, x, group.P)}
		}
	}
	return nil
}
