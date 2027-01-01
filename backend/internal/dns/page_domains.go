package dns

// MayClaim is mayClaimHostname().
func (r *Resource) MayClaim(hostname string) (bool, error) { return r.mayClaim(hostname) }

// Worse gives the result that the user must know of two releases.
func (r Result) Worse(next Result) Result { return r.worse(next) }
