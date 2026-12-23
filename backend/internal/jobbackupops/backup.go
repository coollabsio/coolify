package jobbackupops

import (
	"errors"
	"slices"
	"strconv"
	"time"

	"app/internal/jobcleanup"
)

func (f *fixture) backup(volume bool, now time.Time) (result, error) {
	out := result{Status: "completed"}
	timeout := f.Timeout
	if timeout == 0 {
		timeout = 3600
		if volume {
			timeout = 36000
		}
	}
	if timeout < 0 || timeout > 365*86400 {
		return out, errors.New("invalid backup timeout")
	}
	for i := range f.Executions {
		e := &f.Executions[i]
		f.LastID = max(f.LastID, e.ID)
		if !volume && e.Status == "running" && e.Created.Before(now.Add(-2*time.Duration(timeout)*time.Second)) {
			e.Status = "failed"
		}
	}
	if !volume {
		switch {
		case f.Stopped && !f.Instance:
			return result{Status: "database_not_running"}, nil
		case f.Deploying || f.Busy || f.Undetermined:
			switch {
			case f.Deploying:
				out.Status = "application_deployment_in_progress"
			case f.Busy:
				out.Status = "database_operation_in_progress"
			default:
				out.Status = "no_databases_determined"
				out.Events = []string{"BackupFailed"}
				f.Incident = true
			}
			f.LastID++
			f.Executions = append(f.Executions, jobcleanup.Execution{ID: f.LastID, Status: "failed", Created: now})
			out.Executions = []int64{f.LastID}
			return out, nil
		case len(f.Archives) == 0:
			return result{Status: "no_databases_selected"}, nil
		}
	} else if len(f.Archives) != 1 {
		return out, errors.New("expected one volume archive")
	}

	var succeeded, problem bool
	for _, a := range f.Archives {
		f.LastID++
		e, event := f.archive(a, volume, now, timeout)
		f.Executions = append(f.Executions, e)
		out.Executions = append(out.Executions, e.ID)
		out.Events = append(out.Events, event)
		succeeded = succeeded || e.Status == "success"
		problem = problem || event != "BackupSuccess"
	}
	if succeeded {
		if volume {
			f.retainVolumes(now)
		} else {
			f.Schedule.Retain()
		}
	} else if volume {
		out.Status = "failed"
	}
	if f.Incident && !problem {
		out.Events = append(out.Events, "ScheduledJobRecovered")
	}
	f.Incident = problem
	return out, nil
}

// A provider can finish a multipart upload after the client exits.
// Replay the initial size probe and at most 2 or 13 retries.
func (a archive) confirmedStream() bool {
	checks := 3
	if a.Multipart {
		checks = 14
	}
	return a.Complete && a.Bytes > 0 && slices.Contains(a.ObjectSizes[:min(checks, len(a.ObjectSizes))], a.Bytes)
}

// Match one recorded database dump or volume tar result. Exit 1 from tar
// means a file changed while being read and the archive can still be valid.
func (f *fixture) archive(a archive, volume bool, now time.Time, timeout int) (jobcleanup.Execution, string) {
	e := jobcleanup.Execution{ID: f.LastID, Database: a.Database, Created: now, Filename: "fixture-" + strconv.FormatInt(f.LastID, 10), Status: "success", Size: a.Bytes}
	stream := volume && f.SaveS3 && f.DisableLocal && len(a.Replicas) == 1 && a.Replicas[0].Streamable
	failed := a.Bytes <= 0 || a.Elapsed >= timeout || (a.Exit != 0 && (!volume || a.Exit != 1)) || (stream && !a.Replicas[0].Uploaded)
	if failed && stream && a.confirmedStream() {
		confirmed := a.Replicas[0]
		confirmed.Uploaded = true
		a.Replicas = []replica{confirmed}
		failed = false
	}
	p := recovery{}
	if failed {
		e.Status = "failed"
		e.Size = 0
		if volume {
			e.LocalDeleted = stream || !f.LocalUnavailable
			p.Restart = a.StopPending && f.restartFailure() != ""
			if stream {
				p.Partial = []int64{a.Replicas[0].Store}
			}
		}
	} else if f.SaveS3 {
		for _, r := range a.Replicas {
			if r.Uploaded {
				e.Copies = append(e.Copies, r.Store)
			} else if volume {
				p.Partial = append(p.Partial, r.Store)
			}
		}
	}
	if volume {
		f.cleanup(&p, e.Filename, e.Copies)
		if p.Restart || len(p.Partial) > 0 {
			if f.Pending == nil {
				f.Pending = make(map[int64]recovery)
			}
			f.Pending[e.ID] = p
		}
	}
	if failed {
		if !volume || (e.LocalDeleted && len(p.Partial) == 0) {
			e.Filename = ""
		}
		return e, "BackupFailed"
	}
	if f.SaveS3 {
		if len(a.Replicas) == 0 || len(e.Copies) != len(a.Replicas) {
			if !volume && len(a.Replicas) == 0 {
				f.SaveS3 = false
			}
			return e, "BackupSuccessWithS3Warning"
		}
		if f.DisableLocal {
			if !stream && f.LocalUnavailable {
				return e, "BackupSuccessWithLocalWarning"
			}
			e.LocalDeleted = true
		}
	}
	return e, "BackupSuccess"
}
