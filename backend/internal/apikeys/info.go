package apikeys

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
	d := inspect(private)
	s := Strength{Weak: d.weak, Bits: d.bits}
	if d.kind != nil {
		s.Kind = *d.kind
	}
	return s
}
