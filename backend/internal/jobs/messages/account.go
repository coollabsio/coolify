package messages

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/containerstatus"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/remote"
	"app/internal/serverstate"
	"github.com/redis/go-redis/v9"
)

func init() {
	live.Register("SendVerificationEmailJob", sendVerification, live.Options{Tries: 3, Backoff: []time.Duration{10 * time.Second}})
	live.Register("ApiTokenExpirationWarningJob", warnAboutTokens, live.Options{Tries: 1, Timeout: 2 * time.Minute})
	live.Register("NotifyResourceStoppedJob", notifyStopped, live.Options{Tries: 1, Wait: 2 * time.Minute, DeleteWhenMissingModels: true})
}

func sendVerification(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ User handoff.ModelRef }
	if err := json.Unmarshal(raw, &args); err != nil {
		return live.Fail(err)
	}
	return SendVerificationEmail(ctx, d, args.User.ID)
}

// SendVerificationEmail sends the link that proves the address of a user.
func SendVerificationEmail(ctx context.Context, d *live.Deps, id int64) error {
	var user *apiwrite.Record
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		user, err = u.Load("user", "id=$1", id)
		return err
	})
	if err != nil {
		return err
	}
	if user == nil {
		return live.ErrMissingModel
	}
	settings, err := notify.InstanceSettings(ctx, d)
	if err != nil {
		return err
	}
	if notify.Provider(settings) == "" {
		return errors.New("No email settings found.")
	}
	email := user.Text("email")
	link := strings.TrimRight(notify.BaseURL(settings), "/") + fmt.Sprintf("/email/verify/%d/%x?expires=%d", user.ID(), sha256.Sum256([]byte(email)), d.Now().Add(time.Hour).Unix())
	// Laravel signs with the text of APP_KEY, not with the decoded key.
	mac := hmac.New(sha256.New, []byte(os.Getenv("APP_KEY")))
	mac.Write([]byte(link))
	return notify.SendInstance(ctx, d, settings, notify.VerifyEmail(link+"&signature="+hex.EncodeToString(mac.Sum(nil))), false, email, "")
}

const warningDays = 7 * 24 * time.Hour

// warnAboutTokens tells teams about API tokens that expire soon. A token that lives seven days or less gets the
// warning on its last day, so not right after it is created.
// PHP reads the team id 0 as no team, so the root team gets no warning.
func warnAboutTokens(ctx context.Context, d *live.Deps, _ json.RawMessage) error {
	const due = `t.expires_at > $1 AND t.expires_at <= $2 AND t.api_token_expiration_warning_sent_at IS NULL`
	now := d.Now().UTC().Truncate(time.Second)
	rows, err := d.DB.QueryContext(ctx, `SELECT t.id, t.team_id::bigint FROM personal_access_tokens t
		JOIN teams ON teams.id = t.team_id::bigint AND teams.id <> 0 JOIN team_user m ON m.team_id = teams.id AND m.user_id = t.tokenable_id
		WHERE t.tokenable_type = 'App\Models\User' AND `+due+`
		AND (t.expires_at - t.created_at > interval '7 days' OR t.expires_at <= $3) GROUP BY t.id, t.team_id ORDER BY t.id`,
		now, now.Add(warningDays), now.Add(24*time.Hour))
	if err != nil {
		return err
	}
	defer rows.Close()
	type token struct{ id, team int64 }
	var tokens []token
	for rows.Next() {
		var t token
		if err := rows.Scan(&t.id, &t.team); err != nil {
			return err
		}
		tokens = append(tokens, t)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, t := range tokens {
		err := d.Queue.Push(ctx, handoff.Job{Class: `App\Notifications\ApiTokenExpiringNotification`, Args: handoff.Args{
			"notifiable": handoff.Model("Team", t.team), "token": handoff.Model("PersonalAccessToken", t.id)}})
		if err != nil {
			return err
		}
		_, err = d.DB.ExecContext(ctx, `UPDATE personal_access_tokens t SET api_token_expiration_warning_sent_at = $1, updated_at = $1 WHERE t.id = $3 AND `+due,
			now, now.Add(warningDays), t.id)
		if err != nil {
			return err
		}
	}
	return nil
}

func notifyStopped(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ Resource handoff.ModelRef }
	if err := json.Unmarshal(raw, &args); err != nil {
		return live.Fail(err)
	}
	locks, _ := d.Queue.Redis.(*redis.Client)
	return containerstatus.NotifyStopped(ctx, &serverstate.Env{
		DB: d.DB, Cache: remote.RedisCache{Values: d.Redis, Locks: locks, Prefix: d.CachePrefix}, Remote: d.Remote, Queue: d.Queue, Write: d.Write, Now: d.Now,
	}, args.Resource)
}
