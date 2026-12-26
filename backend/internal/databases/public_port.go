package databases

import (
	"errors"
	"strconv"
	"strings"

	"app/internal/apiwrite"
)

// CheckPublicPort is isPublicPortAlreadyUsed(). It also counts the databases
// that the token cannot see. except is the ID of the changed database, and PHP
// skips that ID in every engine.
func CheckPublicPort(c *apiwrite.Call, server int64, value any, except *int64) error {
	port, err := strconv.ParseFloat(strings.TrimSpace(apiwrite.String(value)), 64)
	if err != nil {
		return errors.New("the public port is not a number")
	}
	parts := []string{}
	for _, e := range Engines {
		if !e.Public() {
			continue
		}
		part := `SELECT id FROM ` + apiwrite.ModelOf(e.kind()).Table + ` WHERE deleted_at IS NULL AND is_public AND public_port=$2 AND (
 destination_type='App\Models\StandaloneDocker' AND destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$1)
 OR destination_type='App\Models\SwarmDocker' AND destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$1))`
		if e.Name == "postgresql" {
			part += " AND id<>0"
		}
		parts = append(parts, part)
	}
	taken, err := c.Exists("("+strings.Join(parts, " UNION ALL ")+") d WHERE $3::bigint IS NULL OR d.id<>$3", server, int64(port), except)
	if err != nil {
		return err
	}
	if taken {
		return apiwrite.FailMessage(400, "Public port already used by another database.")
	}
	return nil
}

// CheckServicePublicPort is isPublicPortAlreadyUsed() with its reply, for the databases of a service.
func CheckServicePublicPort(c *apiwrite.Call, server int64, port any, except int64) error {
	return CheckPublicPort(c, server, port, &except)
}
