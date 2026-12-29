package deploy

import (
	"context"
	"fmt"
	"sync"
	"time"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
)

const (
	// logInterval is also the time between two live updates of the log page.
	logInterval    = time.Second
	maxLogInterval = 10 * time.Second
	// The log is one column, so each write takes longer than the last one. A wait of this many times the last write
	// keeps the writes at about 5% of the time.
	logWaitFactor = 20
)

// outputLog writes the output of one command to the log: the first output at once, and then all new output together
// after each interval. It is safe for concurrent use.
type outputLog struct {
	write func(entries []deployqueue.Entry) error

	lock    sync.Mutex
	pending []deployqueue.Entry
	timer   *time.Timer // Set while a write is planned.
	next    time.Time
	err     error
}

func (o *outputLog) add(e deployqueue.Entry) {
	o.lock.Lock()
	defer o.lock.Unlock()
	if o.err != nil {
		return
	}
	o.pending = append(o.pending, e)
	if o.timer != nil {
		return
	}
	if wait := time.Until(o.next); wait > 0 {
		o.timer = time.AfterFunc(wait, func() {
			o.lock.Lock()
			defer o.lock.Unlock()
			o.flush()
		})
		return
	}
	o.flush()
}

// close writes the rest and returns the first error of a write.
func (o *outputLog) close() error {
	o.lock.Lock()
	defer o.lock.Unlock()
	if o.timer != nil {
		o.timer.Stop()
	}
	o.flush()
	return o.err
}

func (o *outputLog) flush() {
	o.timer = nil
	if len(o.pending) == 0 || o.err != nil {
		return
	}
	started := time.Now()
	// The timer and the output of a command call flush outside the goroutine of the job, where a panic stops the worker
	// with all its jobs.
	func() {
		defer func() {
			if p := recover(); p != nil {
				o.err = fmt.Errorf("panic: %v", p)
			}
		}()
		o.err = o.write(o.pending)
	}()
	o.pending = nil
	o.next = time.Now().Add(min(max(logWaitFactor*time.Since(started), logInterval), maxLogInterval))
}

// writeOutput also works after the deployment took too long or the worker stops, so the last output is not lost.
func (d *deployment) writeOutput(entries []deployqueue.Entry) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(d.ctx), 30*time.Second)
	defer cancel()
	d.log.Remote = d.remoteValues
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error { return d.log.Add(u, entries...) })
}
