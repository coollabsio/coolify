package mcp

import (
	"fmt"
	"strings"
)

var prompts = map[string]func(args fields) string{
	"troubleshoot_application": troubleshootApplication,
	"explain_failed_deploy":    explainFailedDeploy,
}

const troubleshootText = `You are troubleshooting a Coolify application (UUID: ` + "`" + `<uuid>` + "`" + `) for the authenticated team.

Use Coolify MCP tools over HTTP only (no shell/DB). Do not invent UUIDs. Team scope is enforced by the API token.

## Phase A — always available (Coolify DB / API metadata)
1. ` + "`" + `get_application` + "`" + ` uuid=` + "`" + `<uuid>` + "`" + ` — name, status, fqdn, git, build pack.
2. If status is not running (or unknown): ` + "`" + `list_unhealthy_resources` + "`" + ` with sample_only=true, then confirm this app is listed.
3. ` + "`" + `list_deployments` + "`" + ` application_uuid=` + "`" + `<uuid>` + "`" + ` — recent deploy statuses.
4. For any failed/cancelled/in_progress deploy: ` + "`" + `get_deployment` + "`" + ` with that deployment_uuid and **include_log_summary=true** (build failure context without full logs).
5. ` + "`" + `list_env_keys` + "`" + ` resource=application uuid=` + "`" + `<uuid>` + "`" + ` — key **names only** (never values).
6. ` + "`" + `list_application_previews` + "`" + ` uuid=` + "`" + `<uuid>` + "`" + ` if the issue may be PR-related.
7. ` + "`" + `list_storages` + "`" + ` / ` + "`" + `list_scheduled_tasks` + "`" + ` if storage or cron is relevant.

## Phase B — optional live host tools (also for restarting or exited containers: their logs show why they crashed)
8. ` + "`" + `get_logs` + "`" + ` resource=application uuid=` + "`" + `<uuid>` + "`" + ` lines=100–200.
   - If response has ` + "`" + `ok: false` + "`" + `, use ` + "`" + `reason` + "`" + ` and ` + "`" + `next_tools` + "`" + ` — do **not** retry logs blindly.
   - Common reasons: no_container, server_unreachable, no_server.

## Phase C — lifecycle (only if user asked to fix and token has deploy ability)
9. ` + "`" + `control` + "`" + ` or ` + "`" + `deploy` + "`" + ` as appropriate; then poll ` + "`" + `get_deployment` + "`" + `.

## Summary format
- Current status and whether server is reachable
- Last successful vs last failed deploy (or none)
- Evidence from deploy log_summary if any
- Missing env key names if any
- Recommended next operator actions (or control/deploy if already authorized)

Never request secrets, private keys, or unbounded build logs.`

func troubleshootApplication(args fields) string {
	uuid, _ := args.Get("uuid").(string)
	if uuid == "" {
		uuid = "{application_uuid}"
	}
	return strings.ReplaceAll(troubleshootText, "<uuid>", uuid)
}

func explainFailedDeploy(args fields) string {
	deployment, _ := args.Get("deployment_uuid").(string)
	application, _ := args.Get("application_uuid").(string)
	var steps []string
	switch {
	case deployment != "":
		steps = []string{
			"Call `get_deployment` with uuid=`" + deployment + "` and include_log_summary=true, log_lines=60.",
			"Note status, commit, finished_at, and log_summary text (already redacted/truncated).",
			"If application_uuid is present on the result, call `get_application` for context (branch, build pack, fqdn).",
			"Optionally `list_deployments` with that application_uuid to compare with the previous successful deploy.",
		}
	case application != "":
		steps = []string{
			"Call `list_deployments` with application_uuid=`" + application + "` and review the most recent failed/cancelled items.",
			"Pick the failed deployment_uuid and call `get_deployment` with include_log_summary=true.",
			"Call `get_application` with uuid=`" + application + "` for build/git context.",
			"If useful, `list_env_keys` (names only) and `get_logs` for runtime errors after a partial deploy.",
		}
	default:
		steps = []string{
			"Call `list_deployments` (no application filter) to list currently in_progress/queued deployments, or ask the user for application_uuid / deployment_uuid.",
			"Once you have a deployment_uuid, call `get_deployment` with include_log_summary=true.",
		}
	}
	steps = append(steps,
		"Explain the failure in plain language: root cause hypothesis, evidence from log_summary, and safe next steps for the human operator.",
		"Never request or display secret env values, private keys, or full unbounded build logs.")
	for i := range steps {
		steps[i] = fmt.Sprintf("%d. %s", i+1, steps[i])
	}
	return "You are explaining a failed Coolify deployment for the authenticated team.\n\n" + strings.Join(steps, "\n")
}
