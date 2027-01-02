package apiwrite

// WithCount adds the attribute of $query->withCount($relation). The audit event of a deleted model shows it.
func (r *Record) WithCount(relation string, count int64) {
	r.raw.Set(relation+"_count", count)
	r.original.Set(relation+"_count", count)
}
