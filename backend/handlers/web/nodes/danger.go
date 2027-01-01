package nodes

import (
	"errors"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/nodeadmin"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

// Danger is NodeDangerPage::props() for Node/Danger.
func Danger(c *webauth.Context) (*webauth.Response, error) {
	node, err := pageNode(c)
	if err != nil {
		return nil, err
	}
	canDelete := admin(c, node.TeamID)
	volumeData := nodeadmin.VolumeData{}
	if canDelete {
		volumeData, err = nodeadmin.DataOn(c, node)
		if err != nil {
			return nil, err
		}
	}
	return renderPage(c, node, "Node/Danger", defaultTitle(node), inertia.P(
		"canDelete", canDelete,
		"volumeData", inertia.P("volumes", volumeData.Volumes, "copies", volumeData.Copies),
		"deleteUrl", c.Path("node.danger.destroy", "node_uuid", node.UUID),
	))
}

// DangerDestroy is NodeDangerPage::destroy().
func DangerDestroy(c *webauth.Context) (*webauth.Response, error) {
	node, err := actionNode(c)
	if err != nil {
		return nil, err
	}
	if !admin(c, node.TeamID) {
		return nil, webauth.Forbidden
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("force", "sometimes", "boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if err := c.EnsurePassword(in.Text("password")); err != nil {
		return nil, err
	}
	force := in.Boolean("force", false)
	err = c.Write(func(u *apiwrite.Unit) error {
		return nodeadmin.Delete(u, node.ID, force, "ui")
	})
	if err != nil {
		var refusal nodeadmin.Refusal
		if errors.As(err, &refusal) {
			return c.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", "error", "title", "Error", "description", phpvalue.EscapeHTML(string(refusal)))))
		}
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("server.index")))
}
