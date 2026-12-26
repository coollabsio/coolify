package routes

import (
	"app/handlers/webhooks"
	"app/internal/api"
)

// RegisterWebhooks adds the routes that Git providers and Stripe call, behind
// COOLIFY_GO_WEBHOOKS. They have no API token and no rate limit: each handler
// checks a signature or a secret.
func Webhooks(r *api.Router) {
	r.Webhook("POST /webhooks/source/github/events", webhooks.Github)
	r.Webhook("POST /webhooks/source/github/events/manual", webhooks.GithubManual)
	r.Webhook("POST /webhooks/source/gitlab/events", webhooks.Gitlab)
	r.Webhook("POST /webhooks/source/gitlab/events/manual", webhooks.GitlabManual)
	r.Webhook("POST /webhooks/source/bitbucket/events/manual", webhooks.BitbucketManual)
	r.Webhook("POST /webhooks/source/gitea/events", webhooks.Gitea)
	r.Webhook("POST /webhooks/source/gitea/events/manual", webhooks.GiteaManual)
	r.Webhook("POST /webhooks/payments/stripe/events", webhooks.Stripe)
}
