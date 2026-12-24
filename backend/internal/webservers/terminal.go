package webservers

import (
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/remote"
	"app/internal/webauth"
)

// FindInTeam finds a server of one team. The caller checks what the user can do in that team.
func FindInTeam(c *webauth.Context, team int64, uuid string) (*Server, error) {
	return find(c, []int64{team}, uuid)
}

// TerminalServers is ListTerminalTargets::servers(): the reachable servers of the session team with terminal access.
func TerminalServers(c *webauth.Context) ([]*Server, error) {
	rows, err := c.App.DB.QueryContext(c, `SELECT s.id FROM servers s JOIN server_settings t ON t.server_id=s.id
 WHERE s.team_id=$1 AND s.deleted_at IS NULL AND t.is_reachable AND t.is_terminal_enabled ORDER BY s.name`, c.Team.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	out := make([]*Server, len(ids))
	for i, id := range ids {
		if out[i], err = Load(c, c.App.DB, id); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// RunningContainers returns the names of the running containers on a server, in the order of docker ps.
func (s *Server) RunningContainers(c *webauth.Context) ([]string, error) {
	if !s.Functional() {
		return nil, nil
	}
	listed, err := c.App.Write.Remote.Run(c, s.Server.Server, []string{"timeout -k 5s 30s docker ps -a --format '{{json .}}'"}, remote.Opts{Timeout: 45 * time.Second})
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, line := range slices.DeleteFunc(strings.Split(listed.Text, "\n"), func(line string) bool { return line == "" || line == "0" }) {
		value, err := apiwrite.Decode([]byte(line))
		if err != nil {
			return nil, nil // PHP drops the whole list when one line is not JSON.
		}
		if container, _ := value.(*apiwrite.Map); container != nil && strings.Contains(strings.ToLower(apiwrite.String(container.Get("State"))), "running") {
			names = append(names, apiwrite.String(container.Get("Names")))
		}
	}
	return names, nil
}
