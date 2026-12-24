package webstorage

import (
	"app/internal/inertia"
	"app/internal/webauth"
)

// CreateForm is the form for a new storage, with the keys that an SFTP storage can use.
func CreateForm(c *webauth.Context) (inertia.Props, error) {
	keys, err := privateKeys(c)
	return inertia.P("create", createProps(c), "privateKeys", keys), err
}
