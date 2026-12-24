package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestSudoKeepsQuotedTextAndShellWords(t *testing.T) {
	for input, want := range map[string]string{
		"docker ps | grep a":            "sudo docker ps | sudo grep a",
		"docker inspect -f '{{a | b}}'": "sudo docker inspect -f '{{a | b}}'",
		"curl https://x | sh":           "sudo bash -c 'curl https://x | sh'",
		"if ! test -f /x; then":         "if ! sudo test -f /x; then",
		"find / -name x":                "sudo find / -name x",
		"mkdir -p /data/coolify/a":      "sudo mkdir -p /data/coolify/a && sudo find /data/coolify/a -user root -exec chown -h deploy:deploy {} + && sudo chmod o-rwx /data/coolify/a",
	} {
		if got := SudoLines([]string{input}, "deploy")[0]; got != want {
			t.Errorf("SudoLines(%q)\n got %q\nwant %q", input, got, want)
		}
	}
}

func TestACommandCannotFillTheMemory(t *testing.T) {
	result, err := execute(t.Context(), []string{"cat", "/dev/zero"}, nil, 60, nil, nil)
	if failure, ok := errors.AsType[*Error](err); !ok || failure.Message != "The command wrote more than 128 MB." {
		t.Errorf("error: %v", err)
	}
	if len(result.Stdout) != 128<<20 {
		t.Errorf("%d bytes are in the memory", len(result.Stdout))
	}
	seen := 0
	result, err = execute(t.Context(), []string{"head", "-c", "150000000", "/dev/zero"}, nil, 60, func(_, chunk string) { seen += len(chunk) }, nil)
	if err != nil || seen != 150_000_000 || len(result.Stdout) != 128<<20 {
		t.Errorf("%v: %d bytes seen, %d kept", err, seen, len(result.Stdout))
	}
}

func TestTimeoutStopsTheProcessGroupAndHidesTheCommand(t *testing.T) {
	started := time.Now()
	_, err := New(Options{Config: &Config{}}).execute(t.Context(), []string{"sh", "-c", "sleep 30 & echo secret-argument; wait"}, nil, 1, nil, nil)
	failure, ok := errors.AsType[*Error](err)
	if !ok || failure.Code != 124 || failure.Message != "The command on the server timed out after 1 seconds." {
		t.Fatalf("got %v", err)
	}
	if Retryable(err) {
		t.Error("a timed out command must not run again")
	}
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Errorf("stopped after %s", elapsed)
	}
}

func TestCancelledContextEndsTheProcess(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := execute(ctx, []string{"sleep", "30"}, nil, 60, nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

func TestProcessKeepsLargeOutputAndClosesStdinEarly(t *testing.T) {
	input := strings.Repeat("x", 4<<20)
	var streamed int
	result, err := execute(t.Context(), []string{"cat"}, &input, 60, func(_, chunk string) { streamed += len(chunk) }, nil)
	if err != nil || result.Stdout != input || streamed != len(input) {
		t.Fatalf("lost output: %d of %d, %v", len(result.Stdout), len(input), err)
	}
	if result, err := execute(t.Context(), []string{"sh", "-c", "exit 7"}, &input, 60, nil, nil); err != nil || result.Code != 7 {
		t.Fatalf("got %d, %v", result.Code, err)
	}
	if result, _ := execute(t.Context(), []string{"no-such-program"}, nil, 60, nil, nil); result.Code != 127 {
		t.Fatalf("got %d", result.Code)
	}
}

func TestRetryWaitsLikePHPAndRunsAFailedCommandOnce(t *testing.T) {
	r := New(Options{Config: &Config{MaxRetries: 3, HandshakeMaxRetries: 6, RetryBaseDelay: 2, RetryMaxDelay: 15, RetryMultiplier: 2}})
	for _, tc := range []struct {
		failure *Error
		waits   []time.Duration
	}{
		{&Error{"ssh: connect to host a port 22: Connection refused", 255}, []time.Duration{2, 4}},
		{&Error{"kex_exchange_identification: Connection closed by remote host", 255}, []time.Duration{2, 4, 8, 15, 15}},
		{&Error{"dial tcp: Connection refused", 1}, nil},
		{&Error{"Server is disabled.", 0}, nil},
	} {
		var waits []time.Duration
		r.Sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d/time.Second); return nil }
		runs := 0
		err := r.Retry(t.Context(), &Server{}, Opts{}, nil, func() error { runs++; return tc.failure })
		if err != error(tc.failure) || runs != len(tc.waits)+1 || len(waits) != len(tc.waits) {
			t.Errorf("%s: %d runs, waits %v, %v", tc.failure, runs, waits, err)
			continue
		}
		for i := range waits {
			if waits[i] != tc.waits[i] {
				t.Errorf("%s: waits %v", tc.failure, waits)
			}
		}
	}
}

func TestLockLetsOneProcessIn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := NewMemoryCache()
		var inside, most atomic.Int32
		var group sync.WaitGroup
		for range 8 {
			group.Go(func() {
				err := block(t.Context(), cache, "key", time.Minute, time.Minute, func() error {
					most.Store(max(most.Load(), inside.Add(1)))
					time.Sleep(100 * time.Millisecond)
					inside.Add(-1)
					return nil
				})
				if err != nil {
					t.Error(err)
				}
			})
		}
		group.Wait()
		if most.Load() != 1 {
			t.Errorf("%d callers held the lock", most.Load())
		}
		if _, ok, _ := cache.Lock(t.Context(), "key", time.Minute); !ok {
			t.Fatal("the lock was not released")
		}
		if err := block(t.Context(), cache, "key", time.Minute, time.Second, func() error { return nil }); !errors.Is(err, errLockTimeout) {
			t.Errorf("got %v", err)
		}
	})
}

func TestKeyFileIsPrivateAndFollowsTheDatabase(t *testing.T) {
	r := New(Options{Config: &Config{StorageDir: t.TempDir()}})
	key := privateKey{uuid: "k", path: filepath.Join(r.sshDir("keys"), "ssh_key@k"), content: "first"}
	for _, content := range []string{"first", "second"} {
		key.content = content
		if err := r.syncKeyFile(t.Context(), key); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(key.path)
		info, err := os.Stat(key.path)
		if err != nil || string(data) != content || info.Mode().Perm() != 0o600 {
			t.Fatalf("got %q, %v", data, err)
		}
		if err := os.Chmod(key.path, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.syncKeyFile(t.Context(), key); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(key.path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %o", info.Mode().Perm())
	}
}

func TestStreamHidesASplitHostKeyWarning(t *testing.T) {
	warning := "@@@@\n@ WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED! @\n@@@@\nfingerprint\nOffending ED25519 key in /x:1\nPassword authentication is disabled to avoid man-in-the-middle attacks.\n"
	for size := 1; size < len(warning); size += 7 {
		var filter warningFilter
		out := ""
		for text := warning + "real\nerror"; text != ""; {
			part := text[:min(size, len(text))]
			text = text[len(part):]
			out += filter.next(part, false)
		}
		if out += filter.next("", true); out != "real\nerror" {
			t.Errorf("chunks of %d: %q", size, out)
		}
	}
	var filter warningFilter
	if got := filter.next("@later", false) + filter.next("", true); got != "@later" {
		t.Errorf("got %q", got)
	}
}
