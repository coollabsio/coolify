# Notification job comparison

Use only the disposable PostgreSQL queue in `cmd/jobs`. The worker models
Discord, Gotify, ntfy, Pushover, Slack, Telegram, webhook and verification
email jobs. It makes no DNS, HTTP or SMTP requests. It uses synthetic
credentials, fixed test hosts and a one-use signing key. Never copy a real job,
message, credential, email address or service URL into the fixtures.

Run `scripts/test-laravel-go` at the repository root to include the PostgreSQL
tests. The request comparison also needs Composer dependencies and PHP with
curl. The PHP jobs run with a fake resolver and fake HTTP responses. The tests
compare all nine requests, including Mattermost formatting and the Telegram
fallback. PHP checks the Go verification link and its expiration.

## Queue fixtures

After `jobs init`, use the same private schema for these synthetic rows.

```sql
INSERT INTO jobmessages_channels(team_id,channel) VALUES (0,'Webhook');
INSERT INTO jobmessages_requests(team_id,channel,tracked,message,responses)
VALUES (0,'Webhook',true,
        '{"Endpoint":"https://example.com/hook","Payload":{"event":"test"}}',
        '[{"First":{"Status":429}},{"First":{"Status":204}}]')
RETURNING id;
INSERT INTO jobmessages_users(id,email) VALUES (0,'owner@example.com');
```

With a fresh schema, the first request ID is 1. Submit each example separately
to `jobs enqueue` on standard input.

```json
{"kind":"SendWebhookJob","key":"demo","payload":{"team_id":0,"request_id":1},"max_attempts":5,"backoff_seconds":10,"available_at":"2026-01-01T00:00:00Z"}
```

```json
{"kind":"SendVerificationEmailJob","key":"verify","payload":{"user_id":0},"max_attempts":3,"backoff_seconds":10,"available_at":"2026-01-01T00:00:00Z"}
```

Run `jobs work 2026-01-01T00:00:00Z` twice, then `jobs work 2026-01-01T00:00:10Z`.
The first webhook attempt schedules a retry. The email job records the recipient
ID and expiry. The last webhook attempt records success and clears any failure
count. Inspect `jobmessages_requests`, `jobmessages_channels` and
`jobmessages_verifications` in the fixture schema.

One entry in `responses` supplies one attempt. The last entry repeats if needed.
Use a status of 0 for connection failure. Telegram can also consume a
`Fallback` response in the same attempt if the first response rejects button
URLs. A tracked channel records consecutive configuration errors, disables
itself on the third and marks that request with `auto_disabled`. Sending the
administrator alerts and auditing that transition remain with PHP.
