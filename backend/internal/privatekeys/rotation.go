package privatekeys

import (
	"errors"

	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/remote"
	"app/internal/webauth"
	"app/models"
)

// Rotation is PrivateKeyController::rotation(): the state of the last rotation of a key and the servers that still use it.
func Rotation(c *webauth.Context, key *models.PrivateKey) (inertia.Props, error) {
	cache, err := c.App.Write.Cache()
	if err != nil {
		return nil, err
	}
	redis, ok := cache.(remote.RedisCache)
	if !ok {
		return nil, errors.New("privatekeys: no Redis cache")
	}
	state, err := redis.GetValue(c, "private-key-rotation:"+key.UUID)
	if err != nil {
		return nil, err
	}
	text := func(value *phpserialize.Value) any {
		if text, ok := value.Str(); ok {
			return text
		}
		return nil
	}

	rows, known := []inertia.Props{}, map[string]bool{}
	var newKey any
	hasState := state != nil && state.Truthy()
	if hasState {
		for _, item := range state.Get("servers").Items() {
			known[item.Key.String()] = true
			name, _ := item.Value.Get("name").Str()
			transferred := item.Value.Get("transferred")
			rows = append(rows, inertia.P("uuid", item.Key.String(), "name", name, "status", text(item.Value.Get("status")),
				"message", text(item.Value.Get("message")), "reachable", true, "transferred", transferred != nil && transferred.Truthy()))
		}
		if id, ok := state.Get("new_private_key_id").Integer(); ok {
			replacement, err := models.FirstOwned[models.PrivateKey](c, key.TeamID, "", "id=$2", id)
			if err != nil {
				return nil, err
			}
			if replacement != nil {
				newKey = replacement.Name
			}
		}
	}

	servers, err := c.App.DB.QueryContext(c, `SELECT s.uuid,s.name,COALESCE(t.is_reachable,false),COALESCE(s.server_metadata#>>'{transfer,status}','')='transferred'
 FROM servers s LEFT JOIN server_settings t ON t.server_id=s.id WHERE s.team_id=$1 AND s.private_key_id=$2 AND s.deleted_at IS NULL ORDER BY s.ctid`,
		key.TeamID, key.ID)
	if err != nil {
		return nil, err
	}
	defer servers.Close()
	hasServers := false
	for servers.Next() {
		var uuid, name string
		var reachable, transferred bool
		if err := servers.Scan(&uuid, &name, &reachable, &transferred); err != nil {
			return nil, err
		}
		if hasServers = true; !known[uuid] {
			rows = append(rows, inertia.P("uuid", uuid, "name", name, "status", nil, "message", nil, "reachable", reachable, "transferred", transferred))
		}
	}
	if err := servers.Err(); err != nil {
		return nil, err
	}

	var others bool
	if err := c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM applications WHERE private_key_id=$1 AND deleted_at IS NULL)
 OR EXISTS(SELECT 1 FROM github_apps WHERE private_key_id=$1) OR EXISTS(SELECT 1 FROM gitlab_apps WHERE private_key_id=$1)
 OR EXISTS(SELECT 1 FROM gitea_apps WHERE private_key_id=$1) OR EXISTS(SELECT 1 FROM nodes WHERE private_key_id=$1)
 OR EXISTS(SELECT 1 FROM node_workloads WHERE private_key_id=$1) OR EXISTS(SELECT 1 FROM node_stacks WHERE private_key_id=$1)`, key.ID).Scan(&others); err != nil {
		return nil, err
	}
	var status string
	var failure any
	if hasState {
		status, _ = state.Get("status").Str()
		failure = text(state.Get("error"))
	}
	return inertia.P("rows", rows, "hasServers", hasServers, "usedByOthers", others, "hasState", hasState, "failed", status == "failed", "error", failure,
		"newKeyName", newKey, "isRunning", status == "running"), nil
}
