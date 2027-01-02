package models

// SwarmDocker is a row of swarm_dockers.
type SwarmDocker struct {
	DestinationColumns
}

func (SwarmDocker) TableName() string  { return "swarm_dockers" }
func (SwarmDocker) RecordKind() string { return "swarm_docker" }
