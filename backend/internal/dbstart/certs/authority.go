package certs

import "app/internal/apiwrite"

// CreateAuthority makes the CA certificate of a server that has none. It returns nil when the server has one.
func CreateAuthority(u *apiwrite.Unit, server int64) (*Pair, error) {
	if ca, err := storedCA(u, server); err != nil || ca != nil {
		return nil, err
	}
	ca, err := generate("Coolify CA Certificate", nil, caDays, nil)
	if err != nil {
		return nil, failed(err)
	}
	return ca, store(u, ca, server, caDays, apiwrite.M("is_ca_certificate", true, "common_name", "Coolify CA Certificate", "subject_alternative_names", []any{}))
}
