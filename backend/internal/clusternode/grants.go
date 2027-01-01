package clusternode

// GrantTables are the resources of clusters that a grant or the scope of a token can name. The name carries the kind. A preview and a
// service of a stack belong to another resource.
var GrantTables = []string{
	`(SELECT id,environment_id,uuid,name||CASE WHEN database_type IS NULL THEN ' (Cluster application)' ELSE ' (Cluster database)' END AS name
 FROM node_workloads WHERE preview_of_id IS NULL AND node_stack_id IS NULL)`,
	`(SELECT id,environment_id,uuid,name||' (Cluster stack)' AS name FROM node_stacks)`,
}
