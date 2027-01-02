package sshkeys

// MinStrongBits is PrivateKey::MIN_STRONG_RSA_BITS.
const MinStrongBits = minStrongBits

// Strength is what isWeak() and keyInfo() of a private key tell.
type Strength struct {
	Weak bool
	Kind string
	Bits *int
}

// StrengthOf reads a private key. A key that cannot be read is not weak.
func StrengthOf(private string) Strength {
	d := Inspect(private)
	s := Strength{Weak: d.Weak, Bits: d.Bits}
	if d.Kind != nil {
		s.Kind = *d.Kind
	}
	return s
}
