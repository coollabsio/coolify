package clusters

import (
	"errors"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/clusteradmin"
	"app/models"
)

// FirewallRules is GET /clusters/{uuid}/firewall-rules.
func FirewallRules(c *apiwrite.Call) (*apiwrite.Response, error) {
	cluster, err := findCluster(c)
	if err != nil {
		return nil, err
	}
	rules, err := models.List[models.NodeFirewallRule](c.Ctx, "id", "node_cluster_id=$1", cluster.ID)
	if err != nil {
		return nil, err
	}
	list := make([]any, len(rules))
	for i, rule := range rules {
		if list[i], err = firewallRuleResponse(c, rule); err != nil {
			return nil, err
		}
	}
	return apiwrite.JSON(http.StatusOK, list)
}

// AddFirewallRule is POST /clusters/{uuid}/firewall-rules.
func AddFirewallRule(c *apiwrite.Call) (*apiwrite.Response, error) {
	cluster, err := findCluster(c)
	if err != nil {
		return nil, err
	}
	if err := authorizeUpdate(c); err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if err := validate(in, []string{"source_type", "source_uuid", "destination_uuid", "protocol", "port"},
		apiwrite.F("source_type", "required", "string"),
		apiwrite.F("source_uuid", "required", "string"),
		apiwrite.F("destination_uuid", "required", "string"),
		apiwrite.F("protocol", "required", "string"),
		apiwrite.F("port", "sometimes", "integer"),
	); err != nil {
		return nil, err
	}
	rule, created, err := clusteradmin.AddFirewallRule(c.Unit, cluster, in.Text("source_type"), in.Text("source_uuid"),
		in.Text("destination_uuid"), in.Text("protocol"), apiwrite.Int(in.Get("port")))
	if err != nil {
		if invalid, ok := errors.AsType[*clusteradmin.Invalid](err); ok {
			errs := apiwrite.NewErrors()
			for _, item := range invalid.Errors {
				field := item.Field
				switch field {
				case "source":
					field = "source_uuid"
				case "destination":
					field = "destination_uuid"
				}
				errs.Add(field, item.Message)
			}
			return nil, apiwrite.Invalid(errs)
		}
		return nil, answer(err)
	}
	body, err := firewallRuleResponse(c, rule)
	if err != nil {
		return nil, err
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	return apiwrite.JSON(status, body)
}

// RemoveFirewallRule is DELETE /clusters/{uuid}/firewall-rules/{rule_uuid}.
func RemoveFirewallRule(c *apiwrite.Call) (*apiwrite.Response, error) {
	cluster, err := findCluster(c)
	if err != nil {
		return nil, err
	}
	if err := authorizeUpdate(c); err != nil {
		return nil, err
	}
	rule, err := models.First[models.NodeFirewallRule](c.Ctx, "", "node_cluster_id=$1 AND uuid=$2", cluster.ID, c.Param("rule_uuid"))
	if err != nil {
		return nil, err
	}
	if rule == nil {
		return nil, apiwrite.FailMessage(http.StatusNotFound, "Firewall rule not found.")
	}
	if err := clusteradmin.RemoveFirewallRule(c.Unit, cluster, rule); err != nil {
		return nil, answer(err)
	}
	return apiwrite.Message(http.StatusOK, "Firewall rule deleted.")
}

func firewallRuleResponse(c *apiwrite.Call, rule *models.NodeFirewallRule) (*apiwrite.Map, error) {
	sourceType := "workload"
	var sourceUUID, sourceName any
	if rule.SourceNodeID != nil {
		sourceType = "node"
		node, err := models.Find[models.Node](c.Ctx, *rule.SourceNodeID)
		if err != nil {
			return nil, err
		}
		if node != nil {
			sourceUUID, sourceName = node.UUID, node.Name
		}
	} else if rule.SourceWorkloadID != nil {
		workload, err := models.Find[models.NodeWorkload](c.Ctx, *rule.SourceWorkloadID)
		if err != nil {
			return nil, err
		}
		if workload != nil {
			sourceUUID, sourceName = workload.UUID, workload.Name
		}
	}
	destination, err := models.Find[models.NodeWorkload](c.Ctx, rule.DestinationWorkloadID)
	if err != nil {
		return nil, err
	}
	var destinationUUID, destinationName any
	if destination != nil {
		destinationUUID, destinationName = destination.UUID, destination.Name
	}
	return apiwrite.M(
		"uuid", rule.UUID, "source_type", sourceType, "source_uuid", sourceUUID, "source_name", sourceName,
		"destination_uuid", destinationUUID, "destination_name", destinationName,
		"protocol", rule.Protocol, "port", rule.Port, "created_at", models.JSONTime(rule.CreatedAt),
	), nil
}
