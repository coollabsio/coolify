package dns

import (
	"context"
	"log"
	"time"

	"app/internal/apiwrite"
	"app/models"
)

// orphanAge keeps a record without references that was just created.
const orphanAge = time.Hour

// ReleaseOrphans is releaseOrphanedRecords(): it releases the managed records whose resources are all deleted, and old
// records without a reference. A record of the provider is deleted only when Coolify owns it and nothing uses its
// hostname. A record that cannot be released now stays for the next run.
func ReleaseOrphans(ctx context.Context, write *apiwrite.Service, now time.Time) error {
	var records []*models.ManagedDnsRecord
	if err := write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		records, err = models.List[models.ManagedDnsRecord](u.Ctx, "id", "created_at <= $1 OR EXISTS (SELECT 1 FROM managed_dns_record_references f WHERE f.managed_dns_record_id=managed_dns_records.id)",
			now.UTC().Add(-orphanAge).Format("2006-01-02 15:04:05"))
		return err
	}); err != nil {
		return err
	}
	for _, record := range records {
		err := write.InTx(ctx, func(u *apiwrite.Unit) error {
			m := New(u)
			used, err := m.isReferenced(record.ID)
			if err != nil || used {
				return err
			}
			_, err = m.release(record, nil, true, nil)
			return err
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			log.Printf("dns: cannot release the orphaned record %d", record.ID)
		}
	}
	return nil
}

// isReferenced tells if a resource that is not deleted references the record.
func (m *Manager) isReferenced(record int64) (bool, error) {
	references, err := models.List[models.ManagedDnsRecordReference](m.u.Ctx, "id", "managed_dns_record_id=$1", record)
	if err != nil {
		return false, err
	}
	for _, reference := range references {
		if found, err := m.exists(reference.ResourceType, reference.ResourceID); err != nil || found {
			return found, err
		}
	}
	return false, nil
}
