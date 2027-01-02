package apiwrite

import "app/internal/sqltext"

import "app/internal/compose"

// DeleteScansAndSecretLinks is the deleting event of HasImageScans and
// HasSecretManager. Call it from the "deleting" hook of a resource.
func (u *Unit) DeleteScansAndSecretLinks(rec *Record) error {
	for _, from := range []sqltext.SQL{
		"image_scans WHERE resource_type=$1 AND resource_id=$2",
		"image_scan_policies WHERE scope_type=$1 AND scope_id=$2",
		"image_scan_ignores WHERE resource_type=$1 AND resource_id=$2",
		"image_scan_notification_states WHERE resource_type=$1 AND resource_id=$2",
		"secret_manager_links WHERE resourceable_type=$1 AND resourceable_id=$2",
	} {
		if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM "+from, rec.Model.Class, rec.ID()); err != nil {
			return err
		}
	}
	return nil
}

// DeleteStars is the deleted event of HasStars.
func (u *Unit) DeleteStars(rec *Record) error {
	_, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM stars WHERE starrable_type=$1 AND starrable_id=$2", rec.Model.Class, rec.ID())
	return err
}

// DeleteStarsAndLinks is the deleted event of HasStars and HasResourceLinks.
func (u *Unit) DeleteStarsAndLinks(rec *Record) error {
	if err := u.DeleteStars(rec); err != nil {
		return err
	}
	_, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM resource_links WHERE (source_type=$1 AND source_id=$2) OR (target_type=$1 AND target_id=$2)", rec.Model.Class, rec.ID())
	return err
}

// KeepNoindexDomains is HasNoindexDomains::syncNoindexDomains().
func (r *Record) KeepNoindexDomains() error {
	list, _ := r.Get("noindex_domains").([]any)
	if len(list) == 0 {
		return nil
	}
	return r.SetNoindexDomains(list)
}

// SetNoindexDomains is HasNoindexDomains::setNoindexDomains().
func (r *Record) SetNoindexDomains(domains []any) error {
	var names []string
	for _, domain := range domains {
		if name, ok := domain.(string); ok {
			names = append(names, name)
		}
	}
	current := append(compose.DomainList(textPointer(r.Raw("fqdn"))), compose.ComposeDomains(textPointer(r.Raw("docker_compose_domains")))...)
	kept := []any{}
	for _, name := range compose.KeepNoindex(names, current) {
		kept = append(kept, name)
	}
	return r.Set("noindex_domains", kept)
}

func textPointer(value any) *string {
	if value == nil {
		return nil
	}
	text := String(value)
	return &text
}

// SetComputed sets an attribute that a query adds to the row, for example
// withCount(). It never makes the record dirty.
func (r *Record) SetComputed(field string, value any) {
	r.raw.Set(field, value)
	r.original.Set(field, value)
}

// SetObject sets a text as a Stringable. Eloquent compares it with === and
// saves it as a change also when the text stays the same.
func (r *Record) SetObject(field, value string) error {
	r.objects = append(r.objects, field)
	return r.Set(field, value)
}

// SetList sets a text column to a list or an object. Laravel saves its JSON as the text, always as a change, and the audit
// event has the list itself.
func (r *Record) SetList(field string, list any) error {
	if fields, ok := list.(*Map); ok && len(fields.Keys()) == 0 {
		list = []any{}
	}
	text, err := Encode(list)
	if err != nil {
		return err
	}
	if r.lists == nil {
		r.lists = map[string]any{}
	}
	r.lists[field] = list
	return r.SetObject(field, string(text))
}
