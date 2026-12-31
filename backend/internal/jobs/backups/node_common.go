package backups

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"app/internal/live"
	notices "app/internal/notify"
	"app/models"
)

// nodeWorkloadPath is the web path of a cluster application or database page.
func nodeWorkloadPath(ctx context.Context, d *live.Deps, workload *models.NodeWorkload) (string, error) {
	if workload.EnvironmentID == nil {
		return "", nil
	}
	var project, environment string
	err := d.DB.QueryRowContext(ctx, `SELECT p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1`, *workload.EnvironmentID).
		Scan(&project, &environment)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return "/project/" + project + "/environment/" + environment + "/cluster-application/" + workload.UUID, nil
}

// nodeWorkloadLink is NodeWorkload::link(), with base_url() when there is no project or environment.
func nodeWorkloadLink(ctx context.Context, d *live.Deps, workload *models.NodeWorkload) (string, error) {
	path, err := nodeWorkloadPath(ctx, d, workload)
	if err != nil {
		return "", err
	}
	if path == "" {
		return baseURL(ctx, d)
	}
	return strings.TrimRight(notices.AppURL(), "/") + path, nil
}

// nodeVolumeLink is ScheduledVolumeBackup::resourceUrl() for a cluster volume.
func nodeVolumeLink(ctx context.Context, d *live.Deps, workload *models.NodeWorkload) (string, error) {
	path, err := nodeWorkloadPath(ctx, d, workload)
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil
	}
	base, err := baseURL(ctx, d)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(base, "/") + path + "/backups", nil
}
