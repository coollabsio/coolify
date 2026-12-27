package webaction

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/webauth"
	"app/internal/webplace"
)

// Activity reads the output of a remote command for a user who can change its resource or server. Any other user gets 404.
func Activity(c *webauth.Context, id string) (output string, exitCode, failure any, err error) {
	number, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return "", nil, nil, webauth.NotFound
	}
	var description, kind *string
	var subject *int64
	var raw []byte
	err = c.App.DB.QueryRowContext(c, `SELECT description,subject_type,subject_id,COALESCE(properties,'{}') FROM activity_log WHERE id=$1`, number).Scan(&description, &kind, &subject, &raw)
	if IsMissing(err) {
		return "", nil, nil, webauth.NotFound
	}
	if err != nil {
		return "", nil, nil, err
	}
	decoded, err := apiwrite.Decode(raw)
	if err != nil {
		return "", nil, nil, err
	}
	properties, _ := decoded.(*apiwrite.Map)
	if properties == nil {
		properties = apiwrite.M()
	}
	allowed, err := canReadActivity(c, kind, subject, properties)
	if err != nil {
		return "", nil, nil, err
	}
	if !allowed {
		return "", nil, nil, webauth.NotFound
	}
	if description != nil {
		output = activityOutput(*description)
	}
	return output, properties.Get("exitCode"), activity.Failure(properties), nil
}

// canReadActivity is AuthorizeActivityRead.
func canReadActivity(c *webauth.Context, kind *string, subject *int64, properties *apiwrite.Map) (allowed bool, err error) {
	if kind != nil && subject != nil {
		found, allowed, err := canUpdateSubject(c, *kind, *subject)
		if err != nil || found {
			return allowed, err
		}
	}
	// The uuid of a deleted record can belong to another team later, so the team of the activity must match.
	team, err := strconv.ParseInt(apiwrite.String(properties.Get("team_id")), 10, 64)
	if err != nil {
		return false, nil
	}
	if uuid := apiwrite.String(properties.Get("type_uuid")); uuid != "" {
		var id, owner int64
		err := c.App.DB.QueryRowContext(c, `SELECT s.id,p.team_id FROM services s JOIN environments e ON e.id=s.environment_id JOIN projects p ON p.id=e.project_id
 WHERE s.uuid=$1 AND s.deleted_at IS NULL ORDER BY s.id LIMIT 1`, uuid).Scan(&id, &owner)
		if err != nil && !IsMissing(err) {
			return false, err
		}
		if err == nil && owner == team {
			_, allowed, err := canUpdateSubject(c, `App\Models\Service`, id)
			return allowed, err
		}
	}
	if uuid := apiwrite.String(properties.Get("server_uuid")); uuid != "" {
		var owner int64
		err := c.App.DB.QueryRowContext(c, `SELECT team_id FROM servers WHERE uuid=$1 AND deleted_at IS NULL ORDER BY id LIMIT 1`, uuid).Scan(&owner)
		if IsMissing(err) {
			return false, nil
		}
		member := c.User.TeamByID(owner)
		return err == nil && owner == team && member != nil && member.Admin(), err
	}
	return false, nil
}

// canUpdateSubject checks the update policy of the record that an activity belongs to.
func canUpdateSubject(c *webauth.Context, class string, id int64) (found, allowed bool, err error) {
	if class == ServerClass {
		var team int64
		err := c.App.DB.QueryRowContext(c, `SELECT team_id FROM servers WHERE id=$1 AND deleted_at IS NULL`, id).Scan(&team)
		if IsMissing(err) {
			return false, false, nil
		}
		member := c.User.TeamByID(team)
		return err == nil, err == nil && member != nil && member.Admin(), err
	}
	kind := ""
	for _, name := range slices.Concat([]string{"application", "service"}, apiwrite.Databases) {
		if apiwrite.ModelOf(name).Class == class {
			kind = name
		}
	}
	if kind == "" {
		return false, false, nil
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		record, err := webplace.First(u, kind, "id", "id=$1", id)
		if err != nil || record == nil {
			return err
		}
		found = true
		name := "database"
		if kind == "application" || kind == "service" {
			name = kind
		}
		place, err := webplace.Of(c, u, name, record)
		if err != nil || place == nil {
			return err
		}
		allowed, err = place.Can("update")
		return err
	})
	return found, allowed, err
}

// activityOutput is RunRemoteProcess::decodeOutput().
func activityOutput(description string) string {
	var lines []struct {
		Order  json.Number
		Output string
	}
	if json.Unmarshal([]byte(description), &lines) != nil {
		return ""
	}
	order := func(n json.Number) float64 { f, _ := n.Float64(); return f }
	slices.SortStableFunc(lines, func(a, b struct {
		Order  json.Number
		Output string
	}) int {
		return cmp.Compare(order(a.Order), order(b.Order))
	})
	var out strings.Builder
	for _, line := range lines {
		out.WriteString(line.Output)
	}
	return out.String()
}

// ServerClass is the type of a server in polymorphic columns.
const ServerClass = `App\Models\Server`
