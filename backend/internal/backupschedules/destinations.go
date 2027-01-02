package backupschedules

import (
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/sqltext"
	"app/models"
)

// Destinations are the S3 storages of a schedule of the kind scheduled_database_backup or scheduled_volume_backup. The ID is 0
// for a new schedule.
type Destinations struct {
	Kind    string
	ID      int64
	Primary *int64
}

// UnusableStorage is the message for a storage that a schedule cannot get.
const UnusableStorage = "Select a usable S3 storage owned by your team."

// primaryID is 0 without a primary destination.
func (d Destinations) primaryID() int64 {
	if d.Primary == nil {
		return 0
	}
	return *d.Primary
}

// Selected is selectedS3Storages(): the destinations by name, the primary one first.
func (d Destinations) Selected(u *apiwrite.Unit, team int64) ([]*models.S3Storage, error) {
	if d.ID == 0 {
		return nil, nil
	}
	primary := d.primaryID()
	list, err := models.ListOwned[models.S3Storage](u.Ctx, team, "name,id", "id IN (SELECT s3_storage_id FROM "+sqltext.Name(d.Kind)+"_s3_storage WHERE "+sqltext.Name(d.Kind)+"_id=$2)", d.ID)
	if err == nil && len(list) == 0 && d.Primary != nil {
		return models.ListOwned[models.S3Storage](u.Ctx, team, "id", "id=$2", primary)
	}
	return primaryFirst(list, func(storage *models.S3Storage) bool { return storage.ID == primary }), err
}

func primaryFirst(list []*models.S3Storage, primary func(*models.S3Storage) bool) []*models.S3Storage {
	rank := func(storage *models.S3Storage) int {
		if primary(storage) {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(list, func(a, b *models.S3Storage) int { return rank(a) - rank(b) })
	return list
}

// StorageIDs are the IDs of the storages in the same order.
func StorageIDs(list []*models.S3Storage) []int64 {
	out := []int64{}
	for _, storage := range list {
		out = append(out, storage.ID)
	}
	return out
}

// Requested reads s3_storage_uuids and s3_storage_uuid of an API request: the storages with the primary one first. sent is
// false when the request has neither. A storage must belong to the team and be usable, or already be a destination. unknown is
// the message for a storage that the team cannot select.
func (d Destinations) Requested(u *apiwrite.Unit, team int64, in apiwrite.Input, unknown string) (storages []*models.S3Storage, sent bool, err error) {
	field, primary := "s3_storage_uuid", in.Text("s3_storage_uuid")
	items := []any{in.Get(field)}
	if in.Has("s3_storage_uuids") {
		field = "s3_storage_uuids"
		items = formList(in, field)
	} else if apiwrite.Blank(items[0]) {
		return nil, false, nil
	}
	uuids := []string{}
	for _, item := range items {
		if uuid := apiwrite.String(item); (d.Kind == "scheduled_database_backup" || apiwrite.Bool(item)) && !slices.Contains(uuids, uuid) {
			uuids = append(uuids, uuid)
		}
	}
	if in.Get("s3_storage_uuid") == nil && len(uuids) > 0 {
		primary = uuids[0]
	}
	if strings.TrimSpace(primary) != "" && !slices.Contains(uuids, primary) {
		return nil, true, InvalidField{"s3_storage_uuid", "The s3_storage_uuid must be one of the s3_storage_uuids."}
	}
	storages, err = models.ListOwned[models.S3Storage](u.Ctx, team, "name,id", "uuid=ANY($2)", uuids)
	if err != nil {
		return nil, true, err
	}
	if len(storages) != len(uuids) {
		return nil, true, InvalidField{field, unknown}
	}
	current, err := d.Selected(u, team)
	if err != nil {
		return nil, true, err
	}
	selected := StorageIDs(current)
	for _, storage := range storages {
		if !storage.IsUsable && !slices.Contains(selected, storage.ID) {
			return nil, true, InvalidField{field, unknown}
		}
	}
	return primaryFirst(storages, func(storage *models.S3Storage) bool { return storage.UUID == primary }), true, nil
}

// Stored are the IDs of the destinations.
func (d Destinations) Stored(u *apiwrite.Unit) ([]int64, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, "SELECT s3_storage_id FROM "+sqltext.Name(d.Kind)+"_s3_storage WHERE "+sqltext.Name(d.Kind)+"_id=$1 ORDER BY s3_storage_id", d.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		list = append(list, id)
	}
	return list, rows.Err()
}

// NeedTeam tells whether the user needs write access on the whole team, because a storage is not a destination yet. A change
// that turns the S3 backups on counts every storage as new.
func (d Destinations) NeedTeam(stored, storages []int64, turnsOn bool) bool {
	known := append(slices.Clone(stored), d.primaryID())
	return slices.ContainsFunc(storages, func(id int64) bool { return turnsOn || !slices.Contains(known, id) })
}

// Replace is the pivot part of syncS3Storages(). The caller saves the primary destination in the schedule.
func (d Destinations) Replace(u *apiwrite.Unit, stored, storages []int64) error {
	if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM "+sqltext.Name(d.Kind)+"_s3_storage WHERE "+sqltext.Name(d.Kind)+"_id=$1 AND NOT s3_storage_id=ANY($2)", d.ID, append([]int64{}, storages...)); err != nil {
		return err
	}
	for _, id := range storages {
		if slices.Contains(stored, id) {
			continue
		}
		if _, err := u.Tx.ExecContext(u.Ctx, "INSERT INTO "+sqltext.Name(d.Kind)+"_s3_storage ("+sqltext.Name(d.Kind)+"_id,s3_storage_id,created_at,updated_at) VALUES ($1,$2,$3,$3)",
			d.ID, id, u.Now().UTC().Format(time.DateTime)); err != nil {
			return err
		}
	}
	return nil
}

// sync is syncS3Storages(). It gives the attributes that the caller saves in the schedule: the primary destination stays the
// primary one while it is selected.
func (d Destinations) sync(u *apiwrite.Unit, stored, storages []int64) (*apiwrite.Map, error) {
	if err := d.Replace(u, stored, storages); err != nil {
		return nil, err
	}
	switch {
	case d.Primary != nil && slices.Contains(storages, *d.Primary):
		return apiwrite.M(), nil
	case len(storages) > 0:
		return apiwrite.M("s3_storage_id", storages[0]), nil
	}
	return apiwrite.M("s3_storage_id", nil), nil
}
