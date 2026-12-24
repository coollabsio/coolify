package apiwrite

import "app/internal/handoff"

// ReleaseManagedDNS is the deleted event of the ReleasesManagedDnsRecords trait
// (applications, previews and service applications). Call it from their
// "deleted" hooks.
func (u *Unit) ReleaseManagedDNS(rec *Record) error {
	found, err := u.Exists(`managed_dns_record_references WHERE resource_type=$1 AND resource_id=$2
 OR $3 AND resource_type='App\Models\ApplicationPreview' AND resource_id IN (SELECT id FROM application_previews WHERE application_id=$2)`,
		rec.Model.Class, rec.ID(), rec.Model.Type == "application")
	if err == nil && found {
		u.Dispatch(handoff.Job{Class: `App\Jobs\ReleaseManagedDnsRecordsJob`, Args: handoff.Args{"resourceType": rec.Model.Class, "resourceId": rec.ID()}})
	}
	return err
}
