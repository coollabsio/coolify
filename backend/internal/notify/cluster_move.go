package notify

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phptime"
	"app/models"
)

func init() {
	class(`Node\ClusterMoveDnsPending`, clusterMoveDNSPending)
}

// clusterMoveDNSPending is App\Notifications\Node\ClusterMoveDnsPending: domains of a moved resource still reach the cluster
// only through the forward of the v4 proxy (decision 0041).
func clusterMoveDNSPending(b *builder) *Notification {
	move, kind := arg[models.ClusterMove](b, "move"), b.text("kind")
	var hosts []string
	b.read("hosts", &hosts)
	name, url := move.SourceUUID, b.base
	// The source can be deleted already, and its class comes from the database.
	if model := kindOf(strings.TrimPrefix(move.SourceType, `App\Models\`)); slices.Contains([]string{"application", "service"}, model) || strings.HasPrefix(model, "standalone_") {
		list, err := b.ListTrashed(model, "id", "id=$1", move.SourceID)
		check(err)
		if len(list) > 0 {
			name, url = text(list[0], "name"), b.place(list[0]).page(b.base)+"/resource-operations"
		}
	}
	domains, deletes, expires := strings.Join(hosts, ", "), "", ""
	var deletesISO, expiresISO any
	if at := move.DeletesAt(); at != nil {
		deletes, deletesISO = at.Format("2006-01-02"), phptime.ISO(*at)
	}
	if at := move.CertificatesExpireAt; at != nil {
		expires, expiresISO = at.Format("2006-01-02"), phptime.ISO(*at)
	}
	title := "Certificates of moved domains expire soon"
	description := "The certificates of " + domains + " on the cluster expire on " + expires + ". The cluster cannot renew them while DNS points to the v4 server."
	switch kind {
	case "delete_postponed":
		title = "Moved resource kept until DNS changes"
		description = "The domains " + domains + " of '" + name + "' do not all point to the cluster in DNS yet, and the proxy of the v4 server forwards them. " +
			"Coolify keeps the stopped v4 resource until DNS changes, at the latest until " + deletes + "."
	case "delete_soon":
		title = "Moved resource is deleted soon"
		description = "Coolify deletes the stopped v4 resource '" + name + "' on " + deletes + ". Its domains " + domains + " still point to the v4 server, and stop working then."
	}
	const action = "Point the DNS records of the domains to the ingress servers of the cluster. When you changed them, click Stop forwarding in Move to cluster of the resource."
	n := &Notification{event: "server_unreachable"}
	n.alert(DiscordWarning, ":warning: "+title, description, title, description+"\n"+action+"\n"+url)
	n.field("Action", action)
	n.field("Resource", "["+name+"]("+url+")")
	n.cards(title, "warning", description+"<br/>"+action, description+"\n"+action, link("Open resource", url))
	n.telegram = "Coolify: " + description + "\n" + action
	n.mail = email("Coolify: "+title+" ("+name+")", "node-health-changed", "description", description, "details", action, "url", url)
	n.webhook = apiwrite.M("success", false, "message", title, "event", "cluster_move_"+kind, "move_uuid", move.UUID, "resource_name", name,
		"domains", hosts, "deletes_at", deletesISO, "certificates_expire_at", expiresISO, "url", url)
	return n
}
