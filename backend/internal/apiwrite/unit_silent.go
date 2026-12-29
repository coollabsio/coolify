package apiwrite

// SetRaw assigns a column value that already went through the mutator and cast.
func (r *Record) SetRaw(field string, value any) { r.raw.Set(field, value) }

// SaveWithoutHooks writes a record whose model events the caller already
// applied, for example the Compose parser. The audit event and the search cache
// eviction stay.
func (u *Unit) SaveWithoutHooks(rec *Record) error {
	if rec.Exists && rec.Model.ClearsSearchCache && rec.searchable() {
		if err := u.clearSearchCache(rec); err != nil {
			return err
		}
	}
	return u.withoutHooks(rec, u.Save)
}

// DeleteWithoutEvents is a delete by query: no hooks and no audit event.
func (u *Unit) DeleteWithoutEvents(rec *Record) error {
	return u.withoutHooks(rec, func(rec *Record) error {
		rec.Model.Audited, rec.Model.ClearsSearchCache = false, false
		return u.ForceDelete(rec)
	})
}

func (u *Unit) withoutHooks(rec *Record, write func(*Record) error) error {
	named := rec.Model
	model := *named
	// The new type name matches no registered hook, as in SaveQuietly.
	model.Type += " without events"
	model.Hooks, model.Accessors = nil, nil
	rec.Model = &model
	defer func() { rec.Model = named }()
	return write(rec)
}
