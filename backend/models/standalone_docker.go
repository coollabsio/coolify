package models

// StandaloneDocker is a row of standalone_dockers.
type StandaloneDocker struct {
	DestinationColumns
}

func (StandaloneDocker) TableName() string  { return "standalone_dockers" }
func (StandaloneDocker) RecordKind() string { return "standalone_docker" }
