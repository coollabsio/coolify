package dns

import "app/internal/apiwrite"

// OwnershipComment is $record->ownershipComment(). A transfer sends it with the
// record, so the next instance can prove that the record came from this one.
func OwnershipComment(record *apiwrite.Record) string { return ownershipComment(record.UUID()) }
