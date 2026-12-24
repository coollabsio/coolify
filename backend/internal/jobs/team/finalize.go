package team

import (
	"context"
	"encoding/json"

	"app/internal/apiwrite"
	"app/internal/cloneresource"
	"app/internal/handoff"
	"app/internal/live"
)

func init() {
	live.Register("FinalizeResourceMigrationJob", finalizeMigration, live.Options{})
}

// finalizeMigration moves the resource after the copy of its volumes.
func finalizeMigration(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Resource    handoff.ModelRef `json:"resource"`
		Destination handoff.ModelRef `json:"destination"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		resource, err := find(u, args.Resource)
		if err != nil {
			return err
		}
		destination, err := find(u, args.Destination)
		if err != nil {
			return err
		}
		return cloneresource.ApplyDestination(u, resource, &cloneresource.Destination{Record: destination})
	})
}

func find(u *apiwrite.Unit, ref handoff.ModelRef) (*apiwrite.Record, error) {
	class := `App\Models\` + ref.Model
	for _, kind := range append([]string{"application", "service", "standalone_docker", "swarm_docker"}, apiwrite.Databases...) {
		if apiwrite.ModelOf(kind).Class != class {
			continue
		}
		// A queued job also finds a resource in the trash.
		found, err := u.ListTrashed(kind, "id", "id=$1", ref.ID)
		if err != nil || len(found) > 0 {
			return append(found, nil)[0], err
		}
	}
	return nil, live.ErrMissingModel
}
