package models

import "time"

// DestinationColumns are the columns that the Docker networks of a server share.
type DestinationColumns struct {
	ID        int64      `db:"id" json:"id"`
	Name      string     `db:"name" json:"name"`
	UUID      string     `db:"uuid" json:"uuid"`
	Network   string     `db:"network" json:"network"`
	ServerID  int64      `db:"server_id" json:"server_id"`
	CreatedAt *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt *time.Time `db:"updated_at" json:"updated_at"`
}
