package privatekeys

import (
	"app/internal/apiwrite"
	"app/internal/webauth"
	"app/models"
)

// Store is PrivateKey::createAndStore() for a pasted key.
func Store(c *webauth.Context, name, description, private any, team int64) (*models.PrivateKey, error) {
	return store(c, apiwrite.M("name", name, "description", description, "private_key", private, "team_id", team))
}
