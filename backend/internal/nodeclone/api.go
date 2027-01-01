// Package nodeclone copies a cluster application or database, or a cluster stack, into an environment of its team.
// The clone runs on the same cluster and starts stopped.
package nodeclone

import (
	"app/internal/clusternode"
	"app/internal/domains"
)

// Options are the caller of a clone.
type Options struct {
	UserID *int64
	Actor  clusternode.Actor // The access of the user in the team of the source.
	// Sees tells whether the user may see a resource that uses a domain. Nil hides its name in a conflict.
	Sees func(domains.Place) (bool, error)
}
