package jobcleanup

import (
	"slices"
	"time"
)

type Invitation struct {
	Email   string    `json:"email"`
	Created time.Time `json:"created_at"`
}

type User struct {
	Email              string `json:"email"`
	Verified           bool   `json:"verified"`
	ForcePasswordReset bool   `json:"force_password_reset"`
	// Includes personal teams that have more than one member.
	SharedTeam      bool       `json:"shared_team"`
	PendingEmail    *string    `json:"pending_email"`
	EmailChangeCode *string    `json:"email_change_code"`
	Expires         *time.Time `json:"email_change_code_expires_at"`
}

type Throttle struct {
	ID int64 `json:"id"`
	// The fixture resolves morph aliases and includes soft-deleted subjects.
	SubjectExists bool `json:"subject_exists"`
}

type Deployment struct {
	UUID              string     `json:"uuid"`
	Status            string     `json:"status"`
	UpdatedAt         time.Time  `json:"updated_at"`
	FinishedAt        *time.Time `json:"finished_at"`
	Worker            *string    `json:"horizon_job_worker"`
	JobID             *string    `json:"horizon_job_id"`
	Timeout           *int       `json:"dynamic_timeout"`
	ServerID          *int64     `json:"server_id"`
	BuildServerID     *int64     `json:"build_server_id"`
	ApplicationExists bool       `json:"application_exists"`
	ParentUUID        string     `json:"parent_deployment_uuid"`
	CanSyncGithub     bool       `json:"can_sync_github"`
	// Capture follow-up work without dispatching to PHP or contacting a server.
	Log            []string `json:"stderr"`
	Notify         bool     `json:"notify_team"`
	SyncGithub     bool     `json:"sync_github"`
	QueueNext      bool     `json:"queue_next"`
	CleanupServers []int64  `json:"cleanup_servers"`
}

func cleanupInstance(s *State, r request) error {
	now := r.Now
	expired := map[string]bool{}
	s.Invitations = slices.DeleteFunc(s.Invitations, func(i Invitation) bool {
		if i.Created.IsZero() || !i.Created.Before(now.AddDate(0, 0, -3)) {
			return false
		}
		expired[i.Email] = true
		return true
	})
	for _, i := range s.Invitations {
		delete(expired, i.Email)
	}
	s.Users = slices.DeleteFunc(s.Users, func(u User) bool {
		return u.Email != "" && expired[u.Email] && !u.Verified && u.ForcePasswordReset && !u.SharedTeam
	})
	for i := range s.Users {
		u := &s.Users[i]
		if u.Expires != nil && u.Expires.Before(now) {
			u.PendingEmail = nil
			u.EmailChangeCode = nil
			u.Expires = nil
		}
	}
	if !s.NextRetention.After(now) {
		s.NextRetention = now.Add(30 * time.Minute)
		for i := range s.Backups {
			if s.Backups[i].Enabled {
				s.Backups[i].Retain()
			}
		}
	}
	if !s.NextOrphanSweep.After(now) {
		s.NextOrphanSweep = now.Add(time.Hour)
		s.Throttles = slices.DeleteFunc(s.Throttles, func(v Throttle) bool { return !v.SubjectExists })
	}
	for i := range s.Deployments {
		s.Deployments[i].failIfStopped(now)
	}
	return nil
}

func (d *Deployment) failIfStopped(now time.Time) {
	if d.Status != "in_progress" || d.UpdatedAt.IsZero() || d.Worker == nil && d.JobID == nil {
		return
	}
	timeout := 3600
	if d.Timeout != nil {
		timeout = *d.Timeout
	}
	if timeout < 0 || now.Sub(d.UpdatedAt).Seconds() <= float64(timeout)+600 {
		return
	}
	d.Status = "failed"
	d.UpdatedAt = now
	d.FinishedAt = &now
	const separator = "========================================"
	const reason = "Deployment failed: the worker that ran it stopped, for example because the Coolify host ran out of memory. Check the free memory and deploy again."
	d.Log = append(d.Log, separator, reason, separator)
	d.Notify = d.ApplicationExists && d.ParentUUID == ""
	d.SyncGithub = d.CanSyncGithub && d.ParentUUID == ""
	d.QueueNext = d.ApplicationExists
	for _, server := range []*int64{d.ServerID, d.BuildServerID} {
		if server != nil && *server != 0 && !slices.Contains(d.CleanupServers, *server) {
			d.CleanupServers = append(d.CleanupServers, *server)
		}
	}
}
