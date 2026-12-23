// Command jobs runs one isolated job operation against synthetic rows.
// It does not consume, publish to, or otherwise modify PHP queues.
package main

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"app/internal/jobalerts"
	"app/internal/jobbackupops"
	"app/internal/jobbackups"
	"app/internal/jobbilling"
	"app/internal/jobcleanup"
	"app/internal/jobdispatch"
	"app/internal/jobgit"
	"app/internal/jobhealth"
	"app/internal/jobmessages"
	"app/internal/jobplans"
	"app/internal/jobqueue"
	"app/internal/jobsync"
)

var handlers = map[string]jobqueue.Handler{
	"ApiTokenExpirationWarningJob":        jobalerts.ApiTokenExpirationWarning,
	"ApplicationDeploymentJob":            jobplans.ApplicationDeploymentJob,
	"ApplicationPullRequestUpdateJob":     jobgit.ApplicationPullRequestUpdateJob,
	"CancelSupersededDeploymentJob":       jobplans.CancelSupersededDeploymentJob,
	"CheckAndStartSentinelJob":            jobhealth.CheckAndStartSentinelJob,
	"CheckForUpdatesJob":                  jobsync.CheckForUpdatesJob,
	"CheckHelperImageJob":                 jobsync.CheckHelperImageJob,
	"CheckMissingDatabaseBackupsJob":      jobbackups.CheckMissingDatabaseBackups,
	"CheckMissingVolumeBackupsJob":        jobbackups.CheckMissingVolumeBackups,
	"CheckTraefikVersionForServerJob":     jobsync.CheckTraefikVersionForServerJob,
	"CheckTraefikVersionJob":              jobsync.CheckTraefikVersionJob,
	"CleanupHelperContainersJob":          jobcleanup.CleanupHelperContainersJob,
	"CleanupInstanceStuffsJob":            jobcleanup.CleanupInstanceStuffsJob,
	"CleanupLivewireTemporaryUploads":     jobcleanup.CleanupLivewireTemporaryUploads,
	"CleanupOrphanedPreviewContainersJob": jobcleanup.CleanupOrphanedPreviewContainersJob,
	"CleanupUnusedSshKeys":                jobcleanup.CleanupUnusedSshKeys,
	"DatabaseBackupJob":                   jobbackupops.DatabaseBackupJob,
	"DatabaseStartJob":                    jobplans.DatabaseStartJob,
	"DeleteFileDownloadJob":               jobcleanup.DeleteFileDownloadJob,
	"GithubAppPermissionJob":              jobgit.GithubAppPermissionJob,
	"NotifyResourceStoppedJob":            jobalerts.NotifyResourceStopped,
	"ProcessGithubPullRequestWebhook":     jobgit.ProcessGithubPullRequestWebhook,
	"PullChangelog":                       jobsync.PullChangelog,
	"PullTemplatesFromCDN":                jobsync.PullTemplatesFromCDN,
	"RefreshDefaultRedirectJob":           jobhealth.RefreshDefaultRedirectJob,
	"ScheduledJobManager":                 jobdispatch.ScheduledManager,
	"SendMessageToDiscordJob":             jobmessages.SendMessageToDiscordJob,
	"SendMessageToGotifyJob":              jobmessages.SendMessageToGotifyJob,
	"SendMessageToNtfyJob":                jobmessages.SendMessageToNtfyJob,
	"SendMessageToPushoverJob":            jobmessages.SendMessageToPushoverJob,
	"SendMessageToSlackJob":               jobmessages.SendMessageToSlackJob,
	"SendMessageToTelegramJob":            jobmessages.SendMessageToTelegramJob,
	"SendVerificationEmailJob":            jobmessages.SendVerificationEmailJob,
	"SendWebhookJob":                      jobmessages.SendWebhookJob,
	"ServerCheckJob":                      jobhealth.ServerCheckJob,
	"ServerCloudProviderStatusCheckJob":   jobhealth.ServerCloudProviderStatusCheckJob,
	"ServerConnectionCheckJob":            jobhealth.ServerConnectionCheckJob,
	"ServerLimitCheckJob":                 jobhealth.ServerLimitCheckJob,
	"ServerManagerJob":                    jobdispatch.ServerManager,
	"ServerStorageCheckJob":               jobhealth.ServerStorageCheckJob,
	"ServerStorageSaveJob":                jobhealth.ServerStorageSaveJob,
	"StripeProcessJob":                    jobbilling.StripeProcessJob,
	"SubscriptionCheckoutReminderJob":     jobalerts.SubscriptionCheckoutReminder,
	"SubscriptionInvoiceFailedJob":        jobbilling.SubscriptionInvoiceFailedJob,
	"SyncGithubDeploymentJob":             jobgit.SyncGithubDeploymentJob,
	"UpdateStripeCustomerEmailJob":        jobbilling.UpdateStripeCustomerEmailJob,
	"VerifyStripeSubscriptionStatusJob":   jobbilling.VerifyStripeSubscriptionStatusJob,
	"VolumeBackupJob":                     jobbackupops.VolumeBackupJob,
	"VolumeBackupRecoveryJob":             jobbackupops.VolumeBackupRecoveryJob,
}

var installers = []jobqueue.Installer{
	jobalerts.Install,
	jobbackupops.Install,
	jobbackups.Install,
	jobbilling.Install,
	jobcleanup.Install,
	jobdispatch.Install,
	jobgit.Install,
	jobhealth.Install,
	jobmessages.Install,
	jobplans.Install,
	jobsync.Install,
}

var usage = errors.New("usage: jobs init | jobs enqueue < job.json | jobs work RFC3339")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	result, err := run(ctx, os.Args[1:], os.Stdin)
	if errors.Is(err, usage) {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		// Avoid printing connection settings, job inputs or captured data.
		fmt.Fprintln(os.Stderr, "job comparison failed")
		os.Exit(1)
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil || result.State == "failed" {
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, input io.Reader) (jobqueue.Result, error) {
	var j jobqueue.Job
	var tick time.Time
	switch {
	case len(args) == 1 && args[0] == "init":
	case len(args) == 1 && args[0] == "enqueue":
		const maxSize = 1 << 20
		data, err := io.ReadAll(io.LimitReader(input, maxSize+1))
		if err != nil || len(data) > maxSize || jsonv2.Unmarshal(data, &j, jsonv2.RejectUnknownMembers(true)) != nil {
			return jobqueue.Result{}, usage
		}
	case len(args) == 2 && args[0] == "work":
		var err error
		tick, err = time.Parse(time.RFC3339, args[1])
		if err != nil {
			return jobqueue.Result{}, usage
		}
	default:
		return jobqueue.Result{}, usage
	}
	q, err := jobqueue.Open(ctx, os.Getenv("TEST_DATABASE_URL"), os.Getenv("LARAVEL_GO_TEST_SCHEMA"), handlers)
	if err != nil {
		return jobqueue.Result{}, err
	}
	defer q.Close()
	switch args[0] {
	case "init":
		return jobqueue.Result{State: "ready"}, q.Install(ctx, installers...)
	case "enqueue":
		return q.Enqueue(ctx, j)
	default:
		return q.Work(ctx, tick)
	}
}
