package apiwrite

// AuditEvent writes its rows after the commit (DB::afterCommit), and Laravel
// runs the callbacks of a finished savepoint before those of the transaction
// around it. auditOrder keeps the events of one DB::transaction() until its end.
type auditOrder struct {
	finished []func() error
	open     [][]func() error // One list for each open level.
}

func (o *auditOrder) level(fn func() error) error {
	o.open = append(o.open, nil)
	err := fn()
	last := len(o.open) - 1
	if err == nil {
		o.finished = append(o.finished, o.open[last]...)
	}
	o.open = o.open[:last]
	return err
}

// InTransaction is DB::transaction() of PHP code that also uses AsSavepoint. It
// changes the order of the audit events and drops the jobs of a failed fn: all
// writes of a Unit are in one database transaction anyway.
func (u *Unit) InTransaction(fn func() error) error {
	if u.audits != nil {
		return u.audits.level(fn)
	}
	u.audits = &auditOrder{}
	jobs := len(u.after)
	err := u.audits.level(fn)
	events := u.audits.finished
	u.audits = nil
	if err != nil {
		u.after = u.after[:min(jobs, len(u.after))] // fn can commit, which empties the list.
		return err
	}
	for _, write := range events {
		if err := write(); err != nil {
			return err
		}
	}
	return nil
}

// AsSavepoint is withSavepointIfNeeded(), which firstOrCreate() and
// updateOrCreate() use for a new row.
func (u *Unit) AsSavepoint(fn func() error) error {
	if u.audits == nil {
		return fn()
	}
	return u.audits.level(fn)
}

// auditWrite runs the insert of an audit event now, or at the end of InTransaction.
func (u *Unit) auditWrite(write func() error) error {
	if u.audits == nil {
		return write()
	}
	last := len(u.audits.open) - 1
	u.audits.open[last] = append(u.audits.open[last], write)
	return nil
}
