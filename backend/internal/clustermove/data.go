package clustermove

import (
	"context"

	"app/internal/apiwrite"
	"app/internal/clustermovedata"
	"app/internal/workload"
	"app/models"
)

// DataPairs gives each v4 data source of the moved resource and the cluster volume that receives it.
// Volume.NodeID is the server that runs the volume.
func DataPairs(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove) ([]clustermovedata.VolumePair, error) {
	var pairs []clustermovedata.VolumePair
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		fresh, err := models.First[models.ClusterMove](u.Ctx, "", "id=$1", move.ID)
		if err != nil || fresh == nil {
			return err
		}
		source, err := sourceOfMove(u, fresh)
		if err != nil || source == nil {
			return err
		}
		if fresh.NodeStackID != nil {
			stack, err := models.First[models.NodeStack](u.Ctx, "", "id=$1", *fresh.NodeStackID)
			if err != nil || stack == nil {
				return err
			}
			pairs, err = stackDataPairs(u, source, stack)
			return err
		}
		if fresh.NodeWorkloadID == nil {
			return nil
		}
		sources, err := dataSources(u, source)
		if err != nil {
			return err
		}
		volumes, err := models.List[models.NodeVolume](u.Ctx, "id", "node_workload_id=$1 AND detached_at IS NULL", *fresh.NodeWorkloadID)
		if err != nil {
			return err
		}
		byPath := map[string]*models.NodeVolume{}
		for _, volume := range volumes {
			if volume.MountPath != nil {
				byPath[*volume.MountPath] = volume
			}
		}
		for _, item := range sources {
			normalized, ok := workload.NormalizeMountPath(item.MountPath)
			if !ok {
				continue
			}
			volume := byPath[normalized]
			if volume == nil {
				continue
			}
			pairs = append(pairs, clustermovedata.VolumePair{Source: item, Volume: volume})
		}
		return nil
	})
	return pairs, err
}

// Routes are the domains of the cluster resource of a move.
func Routes(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove) ([]clustermovedata.Route, error) {
	return clustermovedata.Routes(ctx, s, move)
}

// ToDataRoutes converts internal routes for clustermovedata.
func ToDataRoutes(list []Route) []clustermovedata.Route {
	return dataRoutes(list)
}

// LatestMove gives the latest move of a v4 resource, or nil.
func LatestMove(ctx context.Context, u *apiwrite.Unit, source *apiwrite.Record) (*models.ClusterMove, error) {
	return models.First[models.ClusterMove](ctx, "id DESC", "source_type=$1 AND source_id=$2", source.Model.Class, source.ID())
}

// LostSettingsFor lists the settings that do not move.
func LostSettingsFor(ctx context.Context, u *apiwrite.Unit, source *apiwrite.Record) ([]string, error) {
	lost, err := lostSettings(u, source)
	if err != nil {
		return nil, err
	}
	if lost == nil {
		lost = []string{}
	}
	return lost, nil
}

// MissingDNSForMove gives the hostnames of a completed move whose DNS misses ingress addresses.
func MissingDNSForMove(ctx context.Context, u *apiwrite.Unit, move *models.ClusterMove) ([]MissingDNS, error) {
	if move == nil || move.Status != Completed {
		return []MissingDNS{}, nil
	}
	return missingDNS(u, move)
}

// DomainDNSFor gives the DNS status of the v4 domains for a cluster.
func DomainDNSFor(ctx context.Context, u *apiwrite.Unit, source *apiwrite.Record, cluster *models.NodeCluster) (domains []DomainDNS, manual []string, addresses []string, hasAutomaticOff bool, err error) {
	return domainDNSStatus(ctx, u, source, cluster)
}
