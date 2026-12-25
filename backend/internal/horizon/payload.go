// Package horizon moves the jobs that PHP queued to the Go worker. They wait in the Redis queues of Laravel Horizon, or
// in failed_jobs, as serialized PHP objects.
package horizon

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"app/internal/cryptreader"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/phpserialize"
)

// payload is what Queue::createPayload() of Laravel writes.
type payload struct {
	UUID        string          `json:"uuid"`
	DisplayName string          `json:"displayName"`
	Job         string          `json:"job"`
	Attempts    int             `json:"attempts"`
	CreatedAt   int64           `json:"createdAt"`
	Data        json.RawMessage `json:"data"`
}

// Read returns the job of a payload for the Go worker. An error means that Go cannot run the job.
func Read(ctx context.Context, db *sql.DB, q *handoff.Queue, raw []byte) (handoff.Envelope, error) {
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil || p.UUID == "" {
		return handoff.Envelope{}, errors.New("the payload is not a job of Laravel")
	}
	e := handoff.Envelope{ID: p.UUID}
	switch p.Job {
	case `App\Queue\GoHandoff@handle`:
		// Go gave this job to PHP, so its arguments have the form of Go already.
		if json.Unmarshal(p.Data, &e) != nil {
			return e, errors.New("the job of Go cannot be read")
		}
		e.Lock, e.Copy, e.FromPHP, e.Before = "", "", false, 0
	case `Illuminate\Queue\CallQueuedHandler@call`:
		var data struct{ Command string }
		if json.Unmarshal(p.Data, &data) != nil {
			return e, errors.New("the job has no command")
		}
		if !strings.HasPrefix(data.Command, "O:") {
			var err error
			if data.Command, err = cryptreader.SerializedString(q.Key, data.Command); err != nil {
				return e, errors.New("the job cannot be decrypted with APP_KEY")
			}
		}
		command, err := phpserialize.ParseInert(data.Command)
		if err != nil {
			return e, err
		}
		job, err := (&reader{ctx, db}).command(command)
		if err != nil {
			return e, err
		}
		sealed, err := q.Seal(job)
		if err != nil {
			return e, err
		}
		e = sealed
		e.FromPHP, e.Before = true, p.Attempts
	default:
		return e, fmt.Errorf("unknown handler %s", p.Job)
	}
	if _, found := live.Arguments(e.Class); !found {
		return handoff.Envelope{ID: p.UUID}, unknown(e.Class)
	}
	e.ID, e.CreatedAt = p.UUID, cmp.Or(p.CreatedAt, q.Now().Unix())
	return e, nil
}

type reader struct {
	ctx context.Context
	db  *sql.DB
}

// command translates the object that the queue stores.
func (r *reader) command(v *phpserialize.Value) (handoff.Job, error) {
	if job, found, err := r.volumes(v); found || err != nil {
		return job, err
	}
	switch v.Class() {
	case `Lorisleiva\Actions\Decorators\JobDecorator`, `Lorisleiva\Actions\Decorators\UniqueJobDecorator`:
		class, _ := v.Property("actionClass").Str()
		names, found := live.Arguments(class)
		if !found {
			return handoff.Job{}, unknown(class)
		}
		args := handoff.Args{}
		for i, item := range v.Property("parameters").Items() {
			name := item.Key.String()
			if at, isInt := item.Key.Index(); isInt {
				if i >= len(names) || at != int64(i) {
					return handoff.Job{}, fmt.Errorf("%s has too many arguments", class)
				}
				name = names[i]
			}
			var err error
			if args[name], err = plain(item.Value); err != nil {
				return handoff.Job{}, err
			}
		}
		return handoff.Job{Class: class, Args: args}, nil
	case `Illuminate\Broadcasting\BroadcastEvent`:
		return r.object(v.Property("event"))
	case `Illuminate\Events\CallQueuedListener`:
		// Each queued listener is a part of the Go job of its event.
		items := v.Property("data").Items()
		if len(items) != 1 {
			return handoff.Job{}, errors.New("the listener has no event")
		}
		return r.object(items[0].Value)
	case `Illuminate\Notifications\SendQueuedNotifications`:
		return r.notification(v)
	}
	return r.object(v)
}

func unknown(class string) error { return fmt.Errorf("Go does not know the class %s", class) }

// object translates a job, an event or a notification, whose properties have the names of the constructor parameters.
func (r *reader) object(v *phpserialize.Value) (handoff.Job, error) {
	class := v.Class()
	names, found := live.Arguments(class)
	if !found {
		return handoff.Job{}, unknown(class)
	}
	args := handoff.Args{}
	for _, name := range names {
		stored := v.Property(name)
		if stored == nil {
			continue // SerializesModels leaves out a property that has its default value.
		}
		var err error
		if args[name], err = plain(stored); err != nil {
			return handoff.Job{}, fmt.Errorf("%s: %w", class, err)
		}
	}
	return handoff.Job{Class: class, Args: args}, r.restore(class, v, args)
}

// channels are the notification channels by the name that they have in Go.
var channels = map[string]string{
	`App\Notifications\Channels\EmailChannel`: "email", `App\Notifications\Channels\TransactionalEmailChannel`: "email", "mail": "email",
	`App\Notifications\Channels\DiscordChannel`: "discord", `App\Notifications\Channels\TelegramChannel`: "telegram",
	`App\Notifications\Channels\SlackChannel`: "slack", `App\Notifications\Channels\PushoverChannel`: "pushover",
	`App\Notifications\Channels\WebhookChannel`: "webhook", `App\Notifications\Channels\NtfyChannel`: "ntfy", `App\Notifications\Channels\GotifyChannel`: "gotify",
}

// notification translates one channel for one recipient, which is what PHP puts in each job.
func (r *reader) notification(v *phpserialize.Value) (handoff.Job, error) {
	stored := v.Property("channels").Items()
	if len(stored) != 1 {
		return handoff.Job{}, errors.New("the notification does not have one channel")
	}
	name, _ := stored[0].Value.Str()
	channel, found := channels[name]
	if !found {
		return handoff.Job{}, fmt.Errorf("unknown notification channel %s", name)
	}
	recipients, err := plain(v.Property("notifiables"))
	if err != nil {
		return handoff.Job{}, err
	}
	if list, isList := recipients.([]any); isList {
		if len(list) != 1 {
			return handoff.Job{}, errors.New("the notification does not have one recipient")
		}
		recipients = list[0]
	}
	recipient, ok := recipients.(handoff.ModelRef)
	if !ok {
		return handoff.Job{}, errors.New("the recipient of the notification is not a record")
	}
	job, err := r.object(v.Property("notification"))
	if err == nil {
		job.Args["notifiable"], job.Args["onlyChannel"] = recipient, channel
	}
	return job, err
}
