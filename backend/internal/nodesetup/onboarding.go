package nodesetup

import (
	"context"
	"errors"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/phptime"
	"app/internal/remote"
	"app/models"
)

// checkTime limits the SSH checks of a new server, because the user waits for the answer of the page.
const checkTime = 80 * time.Second

// The values of "status" in the "onboarding" metadata.
const (
	StatusReview  = "review"
	StatusQueued  = "queued"
	StatusRunning = "running"
	StatusFailed  = "failed"
	StatusReady   = "ready"
)

// Onboarding is the "onboarding" metadata of a Node, never nil.
func Onboarding(node *models.Node) *apiwrite.Map {
	if state, ok := clusternode.Metadata(node).Get("onboarding").(*apiwrite.Map); ok && state != nil {
		return state
	}
	return apiwrite.M()
}

// lostAfter is longer than one run of the job. An installation without a new state for that time has no job any more.
const lostAfter = 30 * time.Minute

// Status is the status of the onboarding. A lost installation counts as failed, so the user can retry it.
func Status(node *models.Node, now time.Time) string {
	state := Onboarding(node)
	status := apiwrite.String(state.Get("status"))
	if status == StatusQueued || status == StatusRunning {
		if changed, err := time.Parse(time.RFC3339, apiwrite.String(state.Get("updated_at"))); err == nil && now.Sub(changed) > lostAfter {
			return StatusFailed
		}
	}
	return status
}

// Progress is the state of an installation. Error is for the user, and Technical has the limited output of the failed step.
type Progress struct{ Status, Step, Label, Error, Technical string }

func (p Progress) metadata(now time.Time) *apiwrite.Map {
	optional := func(text string) any {
		if text == "" {
			return nil
		}
		return text
	}
	return apiwrite.M("status", p.Status, "step", p.Step, "label", p.Label, "error", optional(p.Error), "technical_error", optional(p.Technical), "updated_at", phptime.ISO(now))
}

// Save stores the progress. It returns an error when the Node is gone.
func (p Progress) Save(ctx context.Context, s *apiwrite.Service, node int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		saved, err := clusternode.MergeMetadata(u.Ctx, node, apiwrite.M("onboarding", p.metadata(u.Now())), nil)
		if err == nil && saved == nil {
			err = errGone
		}
		return err
	})
}

// Connection is the first form of the page, after its validation.
type Connection struct {
	Name, IP, User string
	Port, Key      int64
	Callback       string // The address of Coolify for the server.
}

// Connect checks a server over SSH and then creates it. A refused server leaves no record.
func Connect(ctx context.Context, s *apiwrite.Service, team int64, in Connection) (*models.Node, error) {
	free := func(u *apiwrite.Unit) error { return addressFree(u.Ctx, team, in.IP) }
	if err := s.InTx(ctx, free); err != nil {
		return nil, err
	}
	found, err := checkHost(ctx, s.Remote, &models.Node{TeamID: team, PrivateKeyID: in.Key, Name: in.Name, IP: in.IP, User: in.User, Port: in.Port}, in.Callback)
	if err != nil {
		return nil, err
	}
	var node *models.Node
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		// The lock makes a second click wait and then see the first server.
		if _, err := models.Lock[models.Team](u.Ctx, team); err != nil {
			return err
		}
		if err := free(u); err != nil {
			return err
		}
		found.metadata.Set("onboarding", apiwrite.M("status", StatusReview, "step", "review", "label", "Ready to install"))
		node, err = models.Create[models.Node](u.Ctx, apiwrite.M("team_id", team, "private_key_id", in.Key, "name", in.Name, "ip", in.IP, "user", in.User,
			"port", in.Port, "sentinel_url", in.Callback, "metadata", found.metadata))
		return err
	})
	return node, err
}

func addressFree(ctx context.Context, team int64, ip string) error {
	if used, err := models.ExistsOwned[models.Node](ctx, team, "ip=$2", ip); err != nil {
		return err
	} else if used {
		return &Problem{"ip", "The ip has already been taken."}
	}
	if used, err := models.ExistsOwned[models.Server](ctx, team, "ip=$2", ip); err != nil {
		return err
	} else if used {
		return &Problem{"ip", "This address belongs to a server of this team. A v4 server cannot be a Node: Docker Engine and its resources would stop working. Move its resources with Move to cluster instead."}
	}
	return nil
}

func checkHost(ctx context.Context, runner *remote.Runner, node *models.Node, callback string) (*host, error) {
	limited, cancel := context.WithTimeout(ctx, checkTime)
	defer cancel()
	// Only a failure of the server is a problem of the form. Any other error is a defect.
	refused := func(err error, field, message string) error {
		var failed *remote.Error
		if ctx.Err() == nil && (limited.Err() != nil || errors.As(err, &failed) || errors.Is(err, errIncomplete)) {
			return &Problem{field, message}
		}
		return err
	}
	found, err := inspect(limited, runner, node)
	switch {
	case err != nil:
		return nil, refused(err, "ip", "Coolify could not connect to this server. Check the address, SSH key, user, and port.")
	// The installation links /run/docker.sock to Podman, which breaks Docker Engine and each v4 resource of the server.
	case found.coolifyV4:
		return nil, &Problem{"ip", "This server runs Coolify v4 resources. A v4 server cannot be a Node yet. Move its resources with Move to cluster instead."}
	case found.docker:
		return nil, &Problem{"ip", "Docker Engine runs on this server. A Node needs a server without Docker. Use a clean server."}
	}
	if err := checkCallback(limited, runner, node, callback); err != nil {
		return nil, refused(err, "coolifyUrl", "This server could not reach Coolify through the callback URL. Check the URL, protocol, port, DNS, and firewall.")
	}
	return found, nil
}

// ClusterChoice is the second form of the page: a cluster of the team by its UUID, or the name of a new one.
type ClusterChoice struct {
	New        bool
	UUID, Name string
}

// Install puts the server in a cluster and starts the installation.
func Install(ctx context.Context, s *apiwrite.Service, node *models.Node, user int64, choice ClusterChoice) error {
	known := KnownAddresses(ctx, node)
	install := func(ctx context.Context) error {
		return s.InTx(ctx, func(u *apiwrite.Unit) error {
			cluster, err := chooseCluster(u, node.TeamID, user, choice)
			if err != nil {
				return err
			}
			current, err := models.Lock[models.Node](u.Ctx, node.ID)
			switch {
			case err != nil:
				return err
			case current == nil || Onboarding(current).Get("status") != StatusReview:
				return &Problem{"", "This server is not waiting for installation."}
			case choice.New && current.NodeClusterID != nil:
				return &Problem{"", "This server already belongs to a cluster."}
			}
			if err := Assign(u, cluster, current, known); err != nil {
				if refused, ok := errors.AsType[*Problem](err); ok && choice.New {
					refused.Field = "clusterName"
				}
				return err
			}
			return queueInstallation(u, current, user)
		})
	}
	if !choice.New {
		return install(ctx)
	}
	err := clusternode.WithLock(ctx, s, allocationLock, 10*time.Second, 5*time.Second, install)
	if errors.Is(err, apiwrite.ErrLockTimeout) {
		return &Problem{"clusterName", "Another cluster is being created. Try again."}
	}
	return err
}

func chooseCluster(u *apiwrite.Unit, team, user int64, choice ClusterChoice) (*models.NodeCluster, error) {
	if choice.New {
		return createCluster(u, team, user, choice.Name)
	}
	cluster, err := models.LoadOwned[models.NodeCluster](u.Ctx, team, "uuid=$2", choice.UUID)
	if err == nil && cluster == nil {
		err = &Problem{"clusterUuid", "The selected cluster is invalid."}
	}
	return cluster, err
}

// Retry starts a failed installation again. Each step can run on a server that has it already.
func Retry(ctx context.Context, s *apiwrite.Service, id, user int64) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		node, err := models.Lock[models.Node](u.Ctx, id)
		switch {
		case err != nil:
			return err
		case node == nil || Status(node, u.Now()) != StatusFailed:
			return &Problem{"", "Only a failed installation can be retried."}
		case node.NodeClusterID == nil:
			return &Problem{"", "Select a cluster before retrying installation."}
		}
		return queueInstallation(u, node, user)
	})
}

func queueInstallation(u *apiwrite.Unit, node *models.Node, user int64) error {
	metadata := clusternode.Metadata(node)
	metadata.Set("onboarding", Progress{Status: StatusQueued, Step: "queued", Label: "Waiting to start"}.metadata(u.Now()))
	if err := models.Update(u.Ctx, node, apiwrite.M("metadata", metadata)); err != nil {
		return err
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\OnboardNodeJob`, Args: handoff.Args{"nodeId": node.ID, "userId": user}})
	return nil
}
