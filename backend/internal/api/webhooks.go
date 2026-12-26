package api

import (
	"app/handlers/webhooks"
	"go.laravel.com/routing"
)

// RegisterWebhooks adds the routes that Git providers and Stripe call, behind
// COOLIFY_GO_WEBHOOKS. They have no API token and no rate limit: each handler
// checks a signature or a secret.
func (a *App) RegisterWebhooks(routes *routing.Router) {
	routes.Handle("POST /webhooks/source/github/events", a.Write.HandleGuest(webhooks.Github))
	routes.Handle("POST /webhooks/source/github/events/manual", a.Write.HandleGuest(webhooks.GithubManual))
	routes.Handle("POST /webhooks/source/gitlab/events", a.Write.HandleGuest(webhooks.Gitlab))
	routes.Handle("POST /webhooks/source/gitlab/events/manual", a.Write.HandleGuest(webhooks.GitlabManual))
	routes.Handle("POST /webhooks/source/bitbucket/events/manual", a.Write.HandleGuest(webhooks.BitbucketManual))
	routes.Handle("POST /webhooks/source/gitea/events", a.Write.HandleGuest(webhooks.Gitea))
	routes.Handle("POST /webhooks/source/gitea/events/manual", a.Write.HandleGuest(webhooks.GiteaManual))
	routes.Handle("POST /webhooks/payments/stripe/events", a.Write.HandleGuest(webhooks.Stripe))
}
