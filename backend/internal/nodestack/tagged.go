package nodestack

import (
	"context"
	"slices"

	"app/internal/clusternode"
	"app/models"
)

// Tagged gives the applications, databases and services, and the stacks of a tag. It gives none while Nodes are off.
func Tagged(ctx context.Context, team, tag int64) (workloads []*models.NodeWorkload, stacks []*models.NodeStack, err error) {
	if enabled, err := clusternode.Enabled(ctx); err != nil || !enabled {
		return nil, nil, err
	}
	const tagged = "id IN (SELECT taggable_id FROM taggables WHERE tag_id=$2 AND taggable_type=$3)"
	if workloads, err = models.ListOwned[models.NodeWorkload](ctx, team, "id", "preview_of_id IS NULL AND "+tagged, tag, `App\Models\NodeWorkload`); err != nil {
		return nil, nil, err
	}
	stacks, err = models.ListOwned[models.NodeStack](ctx, team, "id", tagged, tag, `App\Models\NodeStack`)
	return workloads, stacks, err
}

// TaggedTargets is what a deployment of the tag deploys. A tagged service of a stack deploys its stack, once.
func TaggedTargets(ctx context.Context, team, tag int64) (workloads []*models.NodeWorkload, stacks []*models.NodeStack, err error) {
	tagged, stacks, err := Tagged(ctx, team, tag)
	if err != nil {
		return nil, nil, err
	}
	for _, w := range tagged {
		if w.NodeStackID == nil {
			workloads = append(workloads, w)
			continue
		}
		if slices.ContainsFunc(stacks, func(s *models.NodeStack) bool { return s.ID == *w.NodeStackID }) {
			continue
		}
		stack, err := models.FirstOwned[models.NodeStack](ctx, team, "", "id=$2", *w.NodeStackID)
		if err != nil {
			return nil, nil, err
		}
		if stack != nil {
			stacks = append(stacks, stack)
		}
	}
	return workloads, stacks, nil
}
