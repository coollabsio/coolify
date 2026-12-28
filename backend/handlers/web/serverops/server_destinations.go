package serverops

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"app/handlers/web/servers"
	"app/internal/apiwrite"
	"app/internal/destinations"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webshell"
)

// titled is the title of a server page.
func titled(s *servers.Server, page string) string {
	return phpvalue.Limit(s.Name, 10) + " > " + page + " | Coolify"
}

// ownServer finds the server of the path and checks that the user is an admin of its team.
func ownServer(c *webauth.Context) (*servers.Server, error) {
	s, err := servers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	return s, s.Authorize(c)
}

func ServerDestinationsPage(c *webauth.Context) (*webauth.Response, error) {
	s, err := servers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	return renderDestinations(c, s, nil)
}

// renderDestinations is ServerDestinationsController::show().
func renderDestinations(c *webauth.Context, s *servers.Server, failed inertia.Props) (*webauth.Response, error) {
	list, err := serverDestinations(c, []int64{s.ID})
	if err != nil {
		return nil, err
	}
	swarm := map[int64]bool{}
	for _, d := range list {
		if d.swarm {
			swarm[d.id] = true
		}
	}
	rows := []inertia.Props{}
	for _, d := range list {
		// PHP tells the type by the id only, so a standalone network with the id of a Swarm network shows as Swarm.
		rows = append(rows, inertia.P("uuid", d.uuid, "network", d.network, "isSwarm", swarm[d.id], "url", c.Path("destination.show", "destination_uuid", d.uuid)))
	}
	var create, deprecation any
	if s.Admin(c) {
		if create, err = destinationForm(c, s); err != nil {
			return nil, err
		}
	}
	if s.IsSwarm() {
		deprecation = swarmDeprecation
	}
	props := inertia.P("title", titled(s, "Destinations"), "isSwarm", s.IsSwarm(), "swarmDeprecation", deprecation, "isFunctional", s.Functional(),
		"canUpdate", s.Admin(c), "destinations", rows, "create", create,
		"urls", inertia.P("scan", serverPath(c, s, "server.destinations.scan"), "add", serverPath(c, s, "server.destinations.add")))
	if len(failed) > 0 {
		props = props.With("errors", failed)
	}
	return servers.Render(c, s, "server.destinations", "Server/Destinations", props)
}

// destinationForm offers the usable servers of the team, and this server also when it is not usable.
func destinationForm(c *webauth.Context, s *servers.Server) (inertia.Props, error) {
	servers, err := usableServers(c)
	if err != nil {
		return nil, err
	}
	options, listed := []inertia.Props{}, false
	for _, item := range servers {
		listed = listed || item.id == s.ID
		options = append(options, inertia.P("value", strconv.FormatInt(item.id, 10), "label", item.name))
	}
	id := strconv.FormatInt(s.ID, 10)
	if !listed {
		options = append(options, inertia.P("value", id, "label", s.Name))
	}
	network, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	return inertia.P("url", serverPath(c, s, "server.destinations.store"), "network", network, "serverId", id, "servers", options), nil
}

// answerDestinations shows the page again with an error toast. The text is HTML.
func answerDestinations(c *webauth.Context, s *servers.Server, html string, failed inertia.Props) (*webauth.Response, error) {
	webshell.FlashToast(c, webshell.HtmlToast("error", html))
	servers.RenderAs(c, s, "server.destinations")
	return renderDestinations(c, s, failed)
}

// ServerDestinationsScan is ServerDestinationsController::scan(): the networks of the server that are no destination yet.
func ServerDestinationsScan(c *webauth.Context) (*webauth.Response, error) {
	s, err := servers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	answer := func(kind, message string, networks []string) (*webauth.Response, error) {
		return c.JSON(http.StatusOK, inertia.P("type", kind, "message", message, "networks", networks))
	}
	if err := s.Authorize(c); err != nil {
		text, ok := messageOf(err)
		if !ok {
			return nil, err
		}
		return answer("error", phpvalue.EscapeHTML(text), []string{})
	}
	if !s.Functional() {
		return answer("error", "The server is not validated or not reachable. Validate it first.", []string{})
	}
	list, err := serverDestinations(c, []int64{s.ID})
	if err != nil {
		return nil, err
	}
	skip := map[string]bool{"bridge": true, "host": true, "none": true}
	for _, d := range list {
		if d.swarm == s.IsSwarm() {
			skip[d.network] = true
		}
	}
	output, err := run(c, s, remote.Opts{IgnoreErrors: true}, `docker network ls --format "{{json .}}"`)
	if err != nil {
		return nil, err
	}
	networks := []string{}
	for line := range strings.SplitSeq(output, "\n") {
		if line == "" || line == "0" {
			continue
		}
		var network struct{ Name string }
		if json.Unmarshal([]byte(line), &network) != nil {
			networks = []string{}
			break
		}
		if !skip[network.Name] {
			networks = append(networks, network.Name)
		}
	}
	if len(networks) == 0 {
		return answer("success", "No new destinations found on this server.", networks)
	}
	return answer("success", "Scan done.", networks)
}

// ServerDestinationsAdd is ServerDestinationsController::add(): a scanned network becomes a destination.
func ServerDestinationsAdd(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if in.Validate(nil, apiwrite.F("network", destinations.NetworkRules...)).Any() {
		return answerDestinations(c, s, "Invalid network name.", nil)
	}
	network := in.Text("network")
	kind, label := destinationKind(s.IsSwarm())
	err = c.Write(func(u *apiwrite.Unit) error {
		taken, err := u.Exists(apiwrite.ModelOf(kind).Table+" WHERE server_id=$1 AND network=$2", s.ID, network)
		if err != nil {
			return err
		}
		if taken {
			return webauth.Refusal("Network already added to this server.")
		}
		docker, err := u.Create(kind, apiwrite.M("name", s.Name+"-"+network, "network", network, "server_id", s.ID))
		if err != nil {
			return err
		}
		return u.Audit("ui.destination.created", apiwrite.M("team_id", s.TeamID, "destination_uuid", docker.UUID(), "destination_name", docker.Get("name"),
			"destination_type", label, "server_uuid", s.UUID))
	})
	var text webauth.Refusal
	if errors.As(err, &text) {
		return answerDestinations(c, s, phpvalue.EscapeHTML(string(text)), nil)
	}
	if err != nil {
		return nil, err
	}
	servers.RenderAs(c, s, "server.destinations")
	return renderDestinations(c, s, nil)
}

// ServerDestinationsStore is ServerDestinationsController::store().
func ServerDestinationsStore(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	id, valid := validInt(c.Input["serverId"])
	if !valid {
		// PHP sends the text to PostgreSQL, which refuses it.
		return nil, fmt.Errorf("invalid server id")
	}
	if id != s.ID {
		servers, err := usableServers(c)
		if err != nil {
			return nil, err
		}
		found := false
		for _, item := range servers {
			found = found || item.id == id
		}
		if !found {
			return answerDestinations(c, s, "Server not found.", nil)
		}
	}
	uuid, err := createDestination(c, id)
	if err != nil {
		text, ok := messageOf(err)
		if !ok {
			return nil, err
		}
		return answerDestinations(c, s, phpvalue.EscapeHTML(text), webaction.InvalidFields(err))
	}
	return c.Redirect(c.Path("destination.show", "destination_uuid", uuid)), nil
}
