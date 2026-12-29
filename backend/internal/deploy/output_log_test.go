package deploy

import (
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"app/internal/deployqueue"
)

func TestOutputIsWrittenTogetherAndInOrder(t *testing.T) {
	type write struct {
		at    time.Duration
		texts []string
	}
	run := func(t *testing.T, took time.Duration, output func(add func(string))) (writes []write) {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			out := &outputLog{write: func(entries []deployqueue.Entry) error {
				w := write{at: time.Since(start)}
				for _, e := range entries {
					w.texts = append(w.texts, e.Text)
				}
				writes = append(writes, w)
				time.Sleep(took)
				return nil
			}}
			output(func(text string) { out.add(deployqueue.Entry{Text: text}) })
			if err := out.close(); err != nil {
				t.Error(err)
			}
			time.Sleep(time.Minute) // A planned write must not come after close.
		})
		return writes
	}
	check := func(name string, got, want []write) {
		t.Helper()
		if !slices.EqualFunc(got, want, func(a, b write) bool { return a.at == b.at && slices.Equal(a.texts, b.texts) }) {
			t.Errorf("%s:\n got %v\nwant %v", name, got, want)
		}
	}
	const ms = time.Millisecond
	check("fast output", run(t, 0, func(add func(string)) {
		for _, text := range []string{"a", "b", "c", "d"} {
			add(text)
			time.Sleep(400 * ms)
		}
	}), []write{{0, []string{"a"}}, {1000 * ms, []string{"b", "c"}}, {1600 * ms, []string{"d"}}})
	check("a silent command still shows its last output", run(t, 0, func(add func(string)) {
		add("a")
		add("b")
		time.Sleep(time.Hour)
	}), []write{{0, []string{"a"}}, {1000 * ms, []string{"b"}}})
	check("slow writes wait longer", run(t, 200*ms, func(add func(string)) {
		add("a")
		add("b")
		time.Sleep(time.Hour)
	}), []write{{0, []string{"a"}}, {4200 * ms, []string{"b"}}})
	check("the wait has a limit", run(t, 5*time.Second, func(add func(string)) {
		add("a")
		add("b")
		time.Sleep(time.Hour)
	}), []write{{0, []string{"a"}}, {15 * time.Second, []string{"b"}}})
	check("no output", run(t, 0, func(func(string)) {}), nil)
}

func TestAFailedLogWriteIsReported(t *testing.T) {
	broken, writes := errors.New("no database"), 0
	out := &outputLog{write: func([]deployqueue.Entry) error { writes++; return broken }}
	out.add(deployqueue.Entry{Text: "a"})
	out.add(deployqueue.Entry{Text: "b"})
	if err := out.close(); !errors.Is(err, broken) || writes != 1 {
		t.Errorf("got %v after %d writes", err, writes)
	}
}
