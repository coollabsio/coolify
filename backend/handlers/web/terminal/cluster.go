package terminal

import (
	"net/http"
	"slices"
	"strings"

	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodestack"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

// Sentinel opens the terminals of a cluster (decision 0018), so no SSH is needed.

const (
	clusterApplication = "cluster-application" // Also a database.
	clusterStack       = "cluster-stack"
)

func isCluster(kind string) bool { return kind == clusterApplication || kind == clusterStack }

// ClusterProps is ClusterTerminalSection::props().
func ClusterProps(c *webauth.Context, kind, uuid string) (inertia.Props, error) {
	enabled, err := clusternode.Enabled(c)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, webauth.NotFound
	}
	return inertia.P("terminal", inertia.P("config", config(), "urls", inertia.P(
		"containers", c.Path("terminal.container.containers", "type", kind, "uuid", uuid),
		"connect", c.Path("terminal.container.connect", "type", kind, "uuid", uuid),
		"keepAlive", c.Path("terminal.auth")))), nil
}

// clusterContainer is TerminalSessionService::clusterWorkload(): the user is an admin of the team of the server and can change the
// workload that runs in the container.
func clusterContainer(c *webauth.Context, node *models.Node, container string) (bool, error) {
	if enabled, err := clusternode.Enabled(c); err != nil || !enabled {
		return false, err
	}
	team := c.User.TeamByID(node.TeamID)
	if team == nil || !team.Admin() || team.TwoFactorRequired && !c.User.TwoFactor || !node.IsReachable || !node.IsUsable || !containerName.Match(container) {
		return false, nil
	}
	found, err := models.First[models.NodeContainer](c, "", "node_id=$1 AND name=$2 AND state='running'", node.ID, container)
	if err != nil || found == nil || found.NodeWorkloadID == nil {
		return false, err
	}
	owner, err := models.FirstOwned[models.NodeWorkload](c, node.TeamID, "", "id=$2", *found.NodeWorkloadID)
	if err != nil || owner == nil {
		return false, err
	}
	access, err := c.AccessTo(node.TeamID)
	if err != nil {
		return false, err
	}
	if allowed, err := clusternode.AllowsWorkload(c, access, clusternode.Write, owner.ID); err != nil || !allowed {
		return false, err
	}
	return workload.RunsIn(c, owner, node.ID, container)
}

// openCluster gives the workloads of an application or a stack. The user can see it and is an admin in its team.
func openCluster(c *webauth.Context, kind, uuid string) ([]*models.NodeWorkload, error) {
	enabled, err := clusternode.Enabled(c)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, webauth.NotFound
	}
	for _, team := range c.User.OpenTeams() {
		access, err := c.AccessTo(team.ID)
		if err != nil {
			return nil, err
		}
		var workloads []*models.NodeWorkload
		var visible bool
		if kind == clusterStack {
			stack, err := models.FirstOwned[models.NodeStack](c, team.ID, "", "uuid=$2", uuid)
			if err != nil {
				return nil, err
			}
			if stack == nil {
				continue
			}
			if visible, err = clusternode.AllowsStack(c, access, clusternode.Read, stack.ID); err != nil {
				return nil, err
			}
			if workloads, err = nodestack.Services(c, stack.ID); err != nil {
				return nil, err
			}
		} else {
			found, err := models.FirstOwned[models.NodeWorkload](c, team.ID, "", "uuid=$2", uuid)
			if err != nil {
				return nil, err
			}
			if found == nil {
				continue
			}
			if visible, err = clusternode.AllowsWorkload(c, access, clusternode.Read, found.ID); err != nil {
				return nil, err
			}
			workloads = []*models.NodeWorkload{found}
		}
		if !visible {
			break
		}
		if !team.Admin() {
			return nil, denied(adminsOnly)
		}
		return workloads, nil
	}
	return nil, webauth.NotFound
}

type clusterChoice struct {
	node            *models.Node
	container, name string // name is the service of a stack, or the container.
}

func (o clusterChoice) target() string { return o.node.UUID + ":" + o.container }

// clusterChoices is ListTerminalContainers::run() for a cluster.
func clusterChoices(c *webauth.Context) ([]clusterChoice, error) {
	workloads, err := openCluster(c, c.Params["type"], c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	var out []clusterChoice
	for _, w := range workloads {
		running, err := workload.RunningContainers(c, w)
		if err != nil {
			return nil, err
		}
		for _, r := range running {
			if !r.Node.IsReachable || !r.Node.IsUsable {
				continue
			}
			name := phpvalue.OrEmpty(w.StackService)
			if name == "" {
				name = r.Container
			}
			out = append(out, clusterChoice{r.Node, r.Container, name})
		}
	}
	slices.SortStableFunc(out, func(a, b clusterChoice) int { return strings.Compare(a.container, b.container) })
	return out, nil
}

func listClusterContainers(c *webauth.Context) (*webauth.Response, error) {
	found, err := clusterChoices(c)
	if err != nil {
		return nil, err
	}
	rows := []inertia.Props{}
	for _, o := range found {
		rows = append(rows, inertia.P("value", o.target(), "label", o.name+" · "+o.node.Name, "name", o.container, "server", o.node.Name))
	}
	return c.JSON(http.StatusOK, inertia.P("containers", rows))
}

func connectCluster(c *webauth.Context) (*webauth.Response, error) {
	found, err := clusterChoices(c)
	if err != nil {
		return nil, err
	}
	target := text(c, "target")
	if problem := wrongTarget(target); problem != "" {
		return refused(c, problem)
	}
	i := slices.IndexFunc(found, func(o clusterChoice) bool { return o.target() == target })
	if i < 0 {
		return refused(c, "Container not found.")
	}
	node, container := found[i].node, found[i].container
	// The terminal server redeems the token in the session team.
	allowed, err := clusterContainer(c, node, container)
	if err != nil {
		return nil, err
	}
	if !allowed || c.Team == nil || c.Team.ID != node.TeamID || !c.Team.Admin() {
		return refused(c, notAllowed)
	}
	r := result{target: true, mode: "shell", hasShell: true, attachPossible: false}
	if supported, _ := clusternode.Supports(node, protocol.CapabilityWorkloadTerminal); !supported {
		return r.refuse(c, "Upgrade Sentinel on this server to open a terminal in its containers.")
	}
	env, err := webaction.Environment(c)
	if err != nil {
		return nil, err
	}
	if r.token, err = newToken(c, env.Cache, "node", node.UUID, container, "shell"); err != nil {
		return nil, err
	}
	return r.answer(c)
}

// redeemNodeContainer is TerminalSessionService::redeemNodeContainer(). The terminal server opens the shell itself.
func redeemNodeContainer(c *webauth.Context, cache remote.RedisCache, payload *phpserialize.Value, node *models.Node) (*webauth.Response, error) {
	container, _ := payload.Get("container").Str()
	allowed, err := clusterContainer(c, node, container)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, denied("Terminal container is not authorized.")
	}
	id, err := startNodeSession(c, cache, payload, node, container, "shell")
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("node", inertia.P("uuid", node.UUID, "container", container), "session_id", id))
}
