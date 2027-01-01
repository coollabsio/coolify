package notify

import (
	"strings"

	"app/internal/apiwrite"
	"app/models"
	"go.laravel.com/str"
)

func init() {
	class(`Node\Failover`, nodeFailover)
}

// failoverItem is one resource of the notification of an automatic failover.
type failoverItem struct {
	Name   string `json:"name"`
	Target string `json:"target"`
	Reason string `json:"reason"`
}

// nodeFailover is App\Notifications\Node\Failover: the result of the automatic failover of an offline cluster
// server (decision 0039), or the notice that it paused because other servers still reach the server.
func nodeFailover(b *builder) *Notification {
	node := arg[models.Node](b, "node")
	paused := b.flag("paused", false)
	var moved, needs []failoverItem
	b.read("moved", &moved)
	b.read("needsYou", &needs)
	return failoverNotification(b, node, paused, moved, needs)
}

func failoverNotification(b *builder, node *models.Node, paused bool, moved, needs []failoverItem) *Notification {
	title := "Automatic failover finished"
	if paused {
		title = "Automatic failover paused"
	}
	success := !paused && len(needs) == 0
	description := failoverDescription(node, paused, moved, needs)
	url := b.base + "/cluster-server/" + node.UUID

	color, icon, level := DiscordError, ":warning: ", "error"
	if success {
		color, icon, level = DiscordSuccess, ":white_check_mark: ", "success"
	}
	n := &Notification{event: "server_unreachable"}
	n.alert(color, icon+title, description, title, description+"\n"+url)
	n.field("Server", "["+node.Name+"]("+url+")")
	n.cards(title, level, description, description, link("Open server", url))
	n.telegram = "Coolify: " + description
	n.mail = email("Coolify: "+title+" ("+node.Name+")", "node-health-changed", "description", description, "url", url)
	event := "server_failover_finished"
	if paused {
		event = "server_failover_paused"
	}
	movedList, needsList := []any{}, []any{}
	for _, item := range moved {
		movedList = append(movedList, apiwrite.M("name", item.Name, "target", item.Target))
	}
	for _, item := range needs {
		needsList = append(needsList, apiwrite.M("name", item.Name, "reason", item.Reason))
	}
	n.webhook = apiwrite.M("success", success, "message", title, "event", event, "server_name", node.Name, "server_uuid", node.UUID,
		"server_type", "cluster", "url", url, "moved", movedList, "needs_you", needsList)
	return n
}

func failoverDescription(node *models.Node, paused bool, moved, needs []failoverItem) string {
	if paused {
		return "Coolify lost the connection to cluster server '" + node.Name + "', but other servers of the cluster still reach it. " +
			"Automatic failover is paused, because the applications probably still run there. Check the Sentinel service and the network between the server and Coolify."
	}
	parts := []string{"Cluster server '" + node.Name + "' is offline."}
	if len(moved) > 0 {
		list := make([]string, len(moved))
		for i, item := range moved {
			list[i] = item.Name + " (to " + item.Target + ")"
		}
		parts = append(parts, sprint("Coolify moved %d %s to other servers: %s.", len(moved), str.Plural("resource", len(moved)), strings.Join(list, ", ")))
	}
	if len(needs) > 0 {
		list := make([]string, len(needs))
		for i, item := range needs {
			list[i] = item.Name + ": " + item.Reason
		}
		verb := "resources need"
		if len(needs) == 1 {
			verb = "resource needs"
		}
		parts = append(parts, sprint("%d %s you: %s Resources with volume data run again when the server comes back. To move another one, use Move to another server on its page.", len(needs), verb, strings.Join(list, " ")))
	}
	return strings.Join(parts, " ")
}
