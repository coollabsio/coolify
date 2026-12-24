package main

import (
	"app/internal/webhooks"
	"go.laravel.com/routing"
)

// registerWebhooks adds the routes that Git providers and Stripe call, behind
// COOLIFY_GO_WEBHOOKS. They have no API token and no rate limit: each handler
// checks a signature or a secret.
func (a *api) registerWebhooks(routes *routing.Router) {
	routes.Handle("POST /webhooks/source/github/events", a.write.HandleGuest(webhooks.Github))
	routes.Handle("POST /webhooks/source/github/events/manual", a.write.HandleGuest(webhooks.GithubManual))
	routes.Handle("POST /webhooks/source/gitlab/events", a.write.HandleGuest(webhooks.Gitlab))
	routes.Handle("POST /webhooks/source/gitlab/events/manual", a.write.HandleGuest(webhooks.GitlabManual))
	routes.Handle("POST /webhooks/source/bitbucket/events/manual", a.write.HandleGuest(webhooks.BitbucketManual))
	routes.Handle("POST /webhooks/source/gitea/events", a.write.HandleGuest(webhooks.Gitea))
	routes.Handle("POST /webhooks/source/gitea/events/manual", a.write.HandleGuest(webhooks.GiteaManual))
	routes.Handle("POST /webhooks/payments/stripe/events", a.write.HandleGuest(webhooks.Stripe))
}
