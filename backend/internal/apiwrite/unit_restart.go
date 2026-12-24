package apiwrite

// Restart drops the rows and side effects since the last Commit and starts the
// next transaction, where PHP catches an exception and goes on.
func (u *Unit) Restart() error {
	if u.Tx != nil { // Commit leaves none after an error.
		u.Tx.Rollback()
	}
	u.after = nil
	clear(u.cache)
	return u.begin()
}

// HasActor is auth()->check(): an API request, and not a live job.
func (u *Unit) HasActor() bool { return u.actor != nil }
