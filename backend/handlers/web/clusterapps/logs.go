package clusterapps

import (
	"errors"
	"fmt"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
)

const maxLines = 10000

func (p *page) logs() (inertia.Props, error) {
	blocks, err := p.logBlocks(p.workload.Name)
	return logProps(p.Context, kind, p.workload.UUID, blocks), err
}

// logBlocks has a viewer for each replica.
func (p *page) logBlocks(title string) ([]inertia.Props, error) {
	read, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	placed, err := workload.Placements(p.unit.Ctx, p.workload)
	if err != nil {
		return nil, err
	}
	blocks, labels := []inertia.Props{}, replicaLabels(placed)
	for i, replica := range placed {
		blocks = append(blocks, inertia.P("workload", p.workload.UUID, "node", replica.Node.UUID, "instance", replica.Instance, "label", labels[i],
			"title", title, "container", replica.Container, "timezone", "UTC", "canRead", read, "canExportRaw", false))
	}
	return blocks, nil
}

func logProps(c *webauth.Context, kind, uuid string, blocks []inertia.Props) inertia.Props {
	at := []string{"type", kind, "uuid", uuid}
	return inertia.P("isStack", kind == stackKind, "blocks", blocks, "maxLines", maxLines, "urls", inertia.P("logs", c.Path("resource.cluster-logs.read", at...),
		"copy", c.Path("resource.cluster-logs.copy", at...), "download", c.Path("resource.cluster-logs.download", at...)))
}

// replicaLabels names the server of each replica, with a number when a server has more than one.
func replicaLabels(placed []workload.Placed) []string {
	replicas, labels := map[int64]int{}, make([]string, len(placed))
	for _, replica := range placed {
		replicas[replica.Node.ID]++
	}
	for i, replica := range placed {
		labels[i] = replica.Node.Name
		if replicas[replica.Node.ID] > 1 {
			labels[i] = fmt.Sprintf("%s #%d", replica.Node.Name, replica.Instance)
		}
	}
	return labels
}

// ReadLogs is the viewer. It shows the logs as they are, because only a user who can change the application reads them.
func ReadLogs(c *webauth.Context) (*webauth.Response, error) {
	lines := wantedLines(c)
	logs, err := readLogs(c, workload.LogOptions{Lines: lines, Since: c.Form().Text("since"), Timestamps: true})
	var refusal *workload.Refusal
	if errors.As(err, &refusal) {
		return c.JSON(http.StatusOK, inertia.P("logs", "", "lines", lines, "unavailable", refusal.Message))
	}
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("logs", logs, "lines", lines, "unavailable", nil))
}

// CopyLogs has the lines of the viewer without the secrets.
func CopyLogs(c *webauth.Context) (*webauth.Response, error) { return exportLogs(c, wantedLines(c)) }

// DownloadLogs has as many lines as possible, without the secrets.
func DownloadLogs(c *webauth.Context) (*webauth.Response, error) { return exportLogs(c, maxLines) }

func exportLogs(c *webauth.Context, lines int64) (*webauth.Response, error) {
	logs, err := readLogs(c, workload.LogOptions{Lines: lines, Timestamps: c.Form().Boolean("timestamps", true), Export: true})
	var refusal *workload.Refusal
	if errors.As(err, &refusal) {
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", phpvalue.EscapeHTML(refusal.Message)))
	}
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("logs", logs))
}

func wantedLines(c *webauth.Context) int64 {
	lines := apiwrite.Int(c.Form().Get("lines"))
	switch {
	case lines == -1 || lines > maxLines:
		return maxLines
	case lines <= 0:
		return 1000
	}
	return lines
}

func readLogs(c *webauth.Context, o workload.LogOptions) (string, error) {
	var id int64
	var container string
	var acting *apiwrite.Service
	err := c.Write(func(u *apiwrite.Unit) error {
		in := c.Form()
		if errs := in.Validate(nil, apiwrite.F("workload", "required", "string", "max:255"), apiwrite.F("node", "required", "string", "max:255"),
			apiwrite.F("instance", "required", "integer", "min:1")); errs.Any() {
			return webauth.Errors(errs)
		}
		p, err := open(c, u, in.Text("workload"))
		if err != nil {
			return err
		}
		owner := p.workload.UUID
		if c.Params["type"] == stackKind {
			if p.stack == nil {
				return webauth.NotFound
			}
			owner = p.stack.UUID
		}
		if c.Params["uuid"] != owner {
			return webauth.NotFound
		}
		if err := p.need(clusternode.Write); err != nil {
			return err
		}
		id, acting = p.workload.ID, (&apiwrite.Call{Unit: u}).Acting()
		container, err = p.container(in.Text("node"), apiwrite.Int(in.Get("instance")))
		return err
	})
	if err != nil {
		return "", err
	}
	return workload.Logs(c, acting, clusternode.Link(), id, container, o)
}

func (p *page) container(node string, instance int64) (string, error) {
	placed, err := workload.Placements(p.unit.Ctx, p.workload)
	if err != nil {
		return "", err
	}
	for _, replica := range placed {
		if replica.Node.UUID != node || replica.Instance != instance {
			continue
		}
		found, err := workload.CurrentContainer(p.unit.Ctx, p.workload, replica.Node.ID, instance)
		if err != nil {
			return "", err
		}
		if found == nil {
			return "", &workload.Refusal{Message: "The application has no container on this server."}
		}
		return found.UUID, nil
	}
	return "", webauth.Missing("Node")
}
