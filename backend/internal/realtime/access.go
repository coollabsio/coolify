package realtime

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/sqltext"
	"app/internal/webauth"

	"github.com/gorilla/websocket"
)

const accessTimeout = 5 * time.Second

// accessRetry is the wait before the one retry of a failed check, for a database that restarts or changes its primary.
const accessRetry = 250 * time.Millisecond

var numberedChannel = regexp.MustCompile(`\Aprivate-(team|user)\.(\d+)\z`)
var deploymentLog = regexp.MustCompile(`\Aprivate-deployment\.([^.]+)\z`)

// Allowed checks the same current permissions at authorization and delivery.
func Allowed(ctx context.Context, db *sqltext.DB, user int64, channel string) (bool, error) {
	allowed, err := confirmed(ctx, db, []int64{user}, channel)
	return allowed[user], err
}

// confirmed is listeners with one retry.
func confirmed(ctx context.Context, db *sqltext.DB, users []int64, channel string) (map[int64]bool, error) {
	allowed, err := listeners(ctx, db, users, channel)
	if err == nil {
		return allowed, nil
	}
	select {
	case <-time.After(accessRetry):
		return listeners(ctx, db, users, channel)
	case <-ctx.Done():
		return nil, err
	}
}

// Resolve a team or deployment once for all subscribers of an event.
func listeners(ctx context.Context, db *sqltext.DB, users []int64, channel string) (map[int64]bool, error) {
	allowed := map[int64]bool{}
	var team int64
	var project, environment, resource string
	if found := numberedChannel.FindStringSubmatch(channel); found != nil {
		id, err := strconv.ParseInt(found[2], 10, 64)
		if err != nil {
			return nil, nil
		}
		if found[1] == "user" {
			var exists bool
			err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=$1)", id).Scan(&exists)
			allowed[id] = exists
			return allowed, err
		}
		team = id
	} else if found := deploymentLog.FindStringSubmatch(channel); found != nil {
		err := db.QueryRowContext(ctx, `SELECT p.team_id,p.uuid,e.uuid,a.uuid FROM application_deployment_queues d
 JOIN applications a ON a.id::text=d.application_id JOIN environments e ON e.id=a.environment_id
 JOIN projects p ON p.id=e.project_id WHERE d.deployment_uuid=$1 AND a.deleted_at IS NULL`, found[1]).Scan(&team, &project, &environment, &resource)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
	} else {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT m.user_id FROM team_user m JOIN teams t ON t.id=m.team_id JOIN users u ON u.id=m.user_id
 WHERE m.user_id=ANY($1) AND m.team_id=$2 AND (NOT COALESCE(t.is_two_factor_required,false) OR u.two_factor_confirmed_at IS NOT NULL)`, users, team)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var user int64
		if err := rows.Scan(&user); err != nil {
			return nil, err
		}
		allowed[user] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if strings.HasPrefix(channel, "private-deployment.") {
		for user := range allowed {
			access, _, err := webauth.MemberAccess(ctx, db, user, team)
			if err != nil {
				return nil, err
			}
			allowed[user] = access != nil && access.Allows("read", project, environment, resource)
		}
	}
	return allowed, nil
}

// Check each user once per channel, outside the server lock. A new subscription
// must not receive an event based on a different user's check.
//
// With an error no user is confirmed, so the caller delivers nothing. The connections stay: a database that fails
// for a moment says nothing about access, and a page that connects again then gets no subscription either.
func (s *Server) checkChannel(channel string) (map[string]bool, error) {
	if s.config.DB == nil || !strings.HasPrefix(channel, "private") {
		return nil, nil
	}
	users := map[string]bool{}
	s.mu.Lock()
	for c := range s.channels[channel] {
		users[c.channels[channel]] = false
	}
	s.mu.Unlock()
	if len(users) == 0 {
		return users, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), accessTimeout)
	defer cancel()
	ids := make([]int64, 0, len(users))
	for id := range users {
		if user, err := strconv.ParseInt(id, 10, 64); err == nil {
			ids = append(ids, user)
		}
	}
	allowed, err := confirmed(ctx, s.config.DB, ids, channel)
	if err != nil {
		return users, err
	}
	for _, id := range ids {
		users[strconv.FormatInt(id, 10)] = allowed[id]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.channels[channel] {
		if allowed, checked := users[c.channels[channel]]; checked && !allowed {
			c.queue = nil
			s.finish(c, websocket.ClosePolicyViolation)
		}
	}
	return users, nil
}
