package activity

import (
	"context"
	"sync"
	"time"

	"app/internal/apiwrite"
	"app/internal/remote"
	"app/internal/sqltext"
)

// output writes the lines of a running command to its activity.
type output struct {
	sync.Mutex
	ctx     context.Context
	service *apiwrite.Service
	now     func() time.Time
	row     *row
	hide    func(string) string
	begin   time.Time
	written time.Time // The time of the last throttled write.
	pending map[string]*string
	streams []string // The order in which the streams printed first.
	err     error
}

func newOutput(ctx context.Context, s *apiwrite.Service, now func() time.Time, r *row, hide func(string) string) *output {
	return &output{ctx: ctx, service: s, now: now, row: r, hide: hide, begin: time.Now(), pending: map[string]*string{}}
}

func (o *output) save(ctx context.Context, columns ...sqltext.SQL) {
	if err := o.row.save(ctx, o.service, o.now(), columns...); err != nil && o.err == nil {
		o.err = err
	}
}

// started merges the process id into the stored properties, so a status that Coolify set meanwhile stays.
func (o *output) started(pid int) {
	o.Lock()
	defer o.Unlock()
	stored, err := load(o.ctx, o.service, o.row.id)
	if err != nil {
		o.err = err
		return
	}
	o.row.properties = stored.properties
	o.row.merge("process_id", int64(pid))
	o.save(o.ctx, "properties")
}

func (o *output) add(stream, chunk string) {
	o.Lock()
	defer o.Unlock()
	if o.pending[stream] == nil {
		o.pending[stream] = new(string)
		o.streams = append(o.streams, stream)
	}
	*o.pending[stream] += chunk
	if text := remote.TakeCompleteOutput(o.pending[stream], false); text != "" {
		o.append(stream, text)
		if at := time.Now(); o.written.IsZero() || at.Sub(o.written) > throttle {
			o.save(o.ctx, "description")
			o.written = at
		}
	}
}

// finish writes the output that has no line end.
func (o *output) finish(ctx context.Context) {
	o.Lock()
	defer o.Unlock()
	found := false
	for _, stream := range o.streams {
		if text := remote.TakeCompleteOutput(o.pending[stream], true); text != "" {
			o.append(stream, text)
			found = true
		}
	}
	if found {
		o.save(ctx, "description")
	}
}

func (o *output) append(stream, text string) {
	order := int64(1)
	if n := len(o.row.description); n > 0 {
		last, _ := o.row.description[n-1].(*apiwrite.Map)
		order = apiwrite.Int(last.Get("order")) + 1
	}
	o.row.description = append(o.row.description, apiwrite.M("type", stream, "output", o.hide(text),
		"timestamp", time.Now().UnixNano(), "batch", int64(0), "order", order))
}
