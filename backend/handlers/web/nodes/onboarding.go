// Package nodes has the pages of Nodes, the servers of clusters.
package nodes

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodesetup"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// serverKeys leaves out the keys for Git and the key of the Coolify host.
const serverKeys = "NOT is_git_related AND id<>0"

// requireNodes answers 404 while the instance does not let users add Nodes.
func requireNodes(c *webauth.Context) error {
	enabled, err := clusternode.Enabled(c)
	if err == nil && !enabled {
		err = webauth.NotFound
	}
	return err
}

// find returns a Node that the user can see. A page visit looks in the session team. An action or a poll of an open page looks in all
// teams of the user, because the user can switch teams in another tab.
func find(c *webauth.Context, uuid string, visit bool) (*models.Node, error) {
	teams := []int64{c.Team.ID}
	if !visit {
		teams = teams[:0]
		for _, team := range c.User.OpenTeams() {
			teams = append(teams, team.ID)
		}
	}
	list, err := models.List[models.Node](c, "id", "uuid=$1 AND team_id=ANY($2)", uuid, teams)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, webauth.Missing("Node")
	}
	access, err := c.AccessTo(list[0].TeamID)
	if err != nil {
		return nil, err
	}
	if !clusternode.View(access) {
		return nil, webauth.Forbidden
	}
	return list[0], nil
}

func admin(c *webauth.Context, team int64) bool {
	member := c.User.TeamByID(team)
	return member != nil && member.Admin()
}

// changing returns the Node of an onboarding action. Only an admin of its team can use one.
func changing(c *webauth.Context) (*models.Node, error) {
	if err := requireNodes(c); err != nil {
		return nil, err
	}
	node, err := find(c, c.Params["node_uuid"], false)
	if err == nil && !admin(c, node.TeamID) {
		err = webauth.Forbidden
	}
	return node, err
}

// Onboarding is the page "Add cluster server". "?server=" has the UUID of the server that the user adds, so a reload continues.
func Onboarding(c *webauth.Context) (*webauth.Response, error) {
	if err := requireNodes(c); err != nil {
		return nil, err
	}
	poll := c.R.Header.Get("X-Inertia-Partial-Component") != ""
	var node *models.Node
	if uuid := c.R.URL.Query().Get("server"); uuid != "" {
		var err error
		if node, err = find(c, uuid, !poll); err != nil {
			return nil, err
		}
	}
	// The poll belongs to the team of the server, and the session team can change in another tab.
	team := c.Team.ID
	if node != nil && poll {
		team = node.TeamID
	}
	if !admin(c, team) {
		return nil, webauth.Forbidden
	}
	step := stepOf(node)
	only := func(number int, load func() (any, error)) any {
		if step != number {
			return nil
		}
		return inertia.Lazy(load)
	}
	var links any
	if node != nil {
		link := func(route string) string { return c.Path(route, "node_uuid", node.UUID) }
		// "View server" opens the list while the server has no page.
		show := c.Path("server.index")
		if c.App.Serves("node.show") {
			show = link("node.show")
		}
		links = inertia.P("show", show, "install", link("node.onboarding.install"), "retry", link("node.onboarding.retry"),
			"imageStorage", link("node.onboarding.image-storage"))
	}
	return c.Render("Node/Onboarding", inertia.P("title", "Add cluster server | Coolify", "step", step,
		"connection", only(1, func() (any, error) { return connectionProps(c, node) }),
		"review", only(2, func() (any, error) { return reviewProps(c, node) }),
		"installation", only(3, func() (any, error) { return installationProps(c, node) }),
		"urls", inertia.P("servers", c.Path("server.index"), "privateKeys", c.Path("security.private-key.index"), "projects", c.Path("project.index"),
			"connect", c.Path("node.onboarding.connect"), "node", links)))
}

func stepOf(node *models.Node) int {
	if node == nil {
		return 1
	}
	switch nodesetup.Onboarding(node).Get("status") {
	case nodesetup.StatusReview:
		return 2
	case nodesetup.StatusQueued, nodesetup.StatusRunning, nodesetup.StatusFailed, nodesetup.StatusReady:
		return 3
	}
	return 1
}

func connectionProps(c *webauth.Context, node *models.Node) (any, error) {
	keys, err := models.ListOwned[models.PrivateKey](c, c.Team.ID, "name", serverKeys)
	if err != nil {
		return nil, err
	}
	options, first := []inertia.Props{}, any(nil)
	for _, key := range keys {
		options = append(options, inertia.P("value", key.ID, "label", key.Name))
	}
	if len(keys) > 0 {
		first = keys[0].ID
	}
	var form inertia.Props
	if node != nil {
		form = inertia.P("name", node.Name, "ip", node.IP, "user", node.User, "port", node.Port, "privateKeyId", node.PrivateKeyID,
			"coolifyUrl", phpvalue.OrEmpty(node.SentinelURL))
	} else {
		name, err := apiwrite.RandomName()
		if err != nil {
			return nil, err
		}
		settings, err := c.Settings()
		if err != nil {
			return nil, err
		}
		form = inertia.P("name", name, "ip", "", "user", "root", "port", 22, "privateKeyId", first, "coolifyUrl", strings.TrimRight(settings.BaseURL(), "/"))
	}
	return inertia.P("form", form, "privateKeys", options), nil
}

func reviewProps(c *webauth.Context, node *models.Node) (any, error) {
	clusters, err := models.ListOwned[models.NodeCluster](c, node.TeamID, "name", "true")
	if err != nil {
		return nil, err
	}
	options := []inertia.Props{}
	form := inertia.P("clusterMode", "new", "clusterUuid", "", "clusterName", "My cluster")
	for i, cluster := range clusters {
		options = append(options, inertia.P("value", cluster.UUID, "label", cluster.Name))
		if i == 0 || node.NodeClusterID != nil && *node.NodeClusterID == cluster.ID {
			form = inertia.P("clusterMode", "existing", "clusterUuid", cluster.UUID, "clusterName", "")
		}
	}
	metadata := clusternode.Metadata(node)
	podman := "Will be installed"
	if apiwrite.Bool(metadata.Get("podman_installed")) {
		podman = "Installed"
	}
	return inertia.P("form", form, "clusters", options, "hostDetails", inertia.P("Hostname", known(metadata, "hostname"), "Operating system", known(metadata, "os"),
		"Architecture", known(metadata, "arch"), "CPU cores", known(metadata, "cpus"), "Package manager", known(metadata, "package_manager"), "Podman", podman)), nil
}

func known(values *apiwrite.Map, key string) string {
	if text := apiwrite.String(values.Get(key)); text != "" {
		return text
	}
	return "Unknown"
}

// OnboardingConnect is step 1: it checks the server and creates it.
func OnboardingConnect(c *webauth.Context) (*webauth.Response, error) {
	if err := requireNodes(c); err != nil {
		return nil, err
	}
	if !admin(c, c.Team.ID) {
		return nil, webauth.Forbidden
	}
	in := c.Form()
	ownKey := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
		if id, ok := webaction.Numeric(value); ok {
			if found, err := models.ExistsOwned[models.PrivateKey](c, c.Team.ID, "id=$2 AND "+serverKeys, id); err == nil && found {
				return nil
			}
		}
		return []string{"The selected private key is invalid."}
	})
	errs := in.Validate(apiwrite.Messages{"attributes.privateKeyId": "private key"},
		apiwrite.F("name", apiwrite.RulesOf("nameRules()")...),
		apiwrite.F("ip", "bail", "required", "string", "max:255", apiwrite.RuleFunc(apiwrite.ValidServerIP)),
		apiwrite.F("user", append(apiwrite.RulesOf("serverUsernameRules()"), "max:255")...),
		apiwrite.F("port", "required|integer|between:1,65535"),
		apiwrite.F("privateKeyId", "bail", "required", "integer", ownKey),
		apiwrite.F("coolifyUrl", "required", "url", "max:255", "starts_with:http://,https://"))
	if errs.Any() {
		return refused(c, errs)
	}
	node, err := nodesetup.Connect(c, c.Acting(), c.Team.ID, nodesetup.Connection{
		Name: in.Text("name"), IP: remote.NormalizeIP(in.Text("ip")), User: in.Text("user"), Port: apiwrite.Int(in.Get("port")),
		Key: apiwrite.Int(in.Get("privateKeyId")), Callback: strings.TrimRight(in.Text("coolifyUrl"), "/"),
	})
	if err != nil {
		return failed(c, err)
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("node.onboarding")+"?server="+url.QueryEscape(node.UUID)))
}

// OnboardingInstall is step 2: it puts the server in a cluster and starts the installation.
func OnboardingInstall(c *webauth.Context) (*webauth.Response, error) {
	node, err := changing(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	choice := nodesetup.ClusterChoice{New: in.Get("clusterMode") == "new"}
	uuid, name := "required", "nullable"
	if choice.New {
		uuid, name = "nullable", "required"
	}
	errs := in.Validate(apiwrite.Messages{"attributes.clusterMode": "cluster", "attributes.clusterUuid": "cluster"},
		apiwrite.F("clusterMode", "required", "in:existing,new"), apiwrite.F("clusterUuid", uuid, "string"), apiwrite.F("clusterName", name, "string", "max:255"))
	if errs.Any() {
		return refused(c, errs)
	}
	choice.UUID, choice.Name = in.Text("clusterUuid"), in.Text("clusterName")
	if err := nodesetup.Install(c, c.Acting(), node, c.User.ID, choice); err != nil {
		return failed(c, err)
	}
	return answer(c)
}

// OnboardingRetry starts a failed installation again.
func OnboardingRetry(c *webauth.Context) (*webauth.Response, error) {
	node, err := changing(c)
	if err != nil {
		return nil, err
	}
	if err := nodesetup.Retry(c, c.Acting(), node.ID, c.User.ID); err != nil {
		return failed(c, err)
	}
	return answer(c)
}

func answer(c *webauth.Context, toasts ...inertia.Props) (*webauth.Response, error) {
	return c.JSON(http.StatusOK, inertia.P("toasts", append([]inertia.Props{}, toasts...)))
}

// refused answers the errors by field, and a toast with the first one.
func refused(c *webauth.Context, errs *apiwrite.Errors) (*webauth.Response, error) {
	toast := webshell.TitledToast("error", "Error", phpvalue.EscapeHTML(errs.First()))
	return c.JSON(http.StatusUnprocessableEntity, inertia.P("errors", errs, "toasts", []inertia.Props{toast}))
}

func failed(c *webauth.Context, err error) (*webauth.Response, error) {
	problem, ok := errors.AsType[*nodesetup.Problem](err)
	switch {
	case !ok:
		return nil, webauth.Translated(err)
	case problem.Field == "":
		return nil, &webauth.Abort{Status: http.StatusUnprocessableEntity, Message: problem.Message}
	}
	errs := apiwrite.NewErrors()
	errs.Add(problem.Field, problem.Message)
	return refused(c, errs)
}
