package jobbackupops

import (
	"slices"
	"strings"
	"time"
)

// As in VolumeBackupRecoveryJob, service failures wait for a new dispatch.
// Authentication, bucket and command errors instead require attention.
func (f *fixture) restartFailure() string {
	if f.MissingServer {
		return ""
	}
	if f.RestartExit == 255 {
		return "server_unreachable"
	}
	text := strings.ToLower(f.RestartError)
	for _, fragment := range []string{"ssh connection failed", "connection refused", "connection timed out", "operation timed out", "no route to host", "network is unreachable", "could not resolve hostname", "permission denied (publickey", "host key verification failed"} {
		if strings.Contains(text, fragment) {
			return "server_unreachable"
		}
	}
	if text != "" || f.RestartExit != 0 {
		return "remote_command"
	}
	return ""
}

func s3Failure(code string) string {
	switch code {
	case "InvalidAccessKeyId", "SignatureDoesNotMatch", "AccessDenied":
		return "s3_auth"
	case "NoSuchBucket":
		return "s3_bucket"
	default:
		return "unknown"
	}
}

// Every incomplete replica gets its own cleanup attempt. Uploaded replicas
// can never be cleanup targets, even if a stale request still mentions them.
func (f *fixture) cleanup(p *recovery, filename string, live []int64) string {
	var category string
	var remaining []int64
	for _, store := range p.Partial {
		if filename == "" || slices.Contains(live, store) || slices.Contains(f.MissingStores, store) {
			continue
		}
		if code := f.CleanupErrors[store]; code != "" {
			if category == "" {
				category = s3Failure(code)
			}
			remaining = append(remaining, store)
		}
	}
	p.Partial = remaining
	return category
}

func (f *fixture) recover(id int64, now time.Time) result {
	p := f.Pending[id]
	if p.Attention || (!p.Restart && len(p.Partial) == 0) {
		return result{Status: "ignored"}
	}
	for _, e := range f.Executions {
		if e.ID != id {
			continue
		}
		var failure string
		if p.Restart {
			failure = f.restartFailure()
			p.Restart = failure != ""
		}
		if category := f.cleanup(&p, e.Filename, e.Copies); failure == "" {
			failure = category
		}
		if failure == "" {
			delete(f.Pending, id)
			return result{Status: "recovered"}
		}
		p.Last = &now
		p.Category = failure
		p.Attention = failure != "server_unreachable"
		f.Pending[id] = p
		out := result{Status: failure}
		if p.Attention {
			out.Events = []string{"RecoveryFailed"}
		}
		return out
	}
	return result{Status: "ignored"}
}
