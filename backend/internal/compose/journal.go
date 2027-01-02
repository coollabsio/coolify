package compose

// ChangeKind tells what a Change did to its row.
type ChangeKind int

const (
	Created ChangeKind = iota
	Updated
	Deleted
	CreatedPreviewCopy // the preview copy of a variable, which has no audit event
	FilesRead          // ServerFilesFromServerJob for a *Part, or for the application with a nil Row
)

// Change is one write of the parser. The caller repeats the writes in this
// order, so the new IDs and the audit events are the ones of PHP.
type Change struct {
	Kind ChangeKind
	// Row is a *Part, *Volume, *File, *Database, *Variable, or Columns of the resource itself.
	Row any
	// Variable holds the values of a *Variable at the time of the write.
	Variable Variable
	// WritesValue tells that the write contains the value of the variable.
	WritesValue bool
}

// Columns are changed columns of the service or application. A nil pointer is NULL.
type Columns []Column

type Column struct {
	Name  string
	Value any // *string, *php.Array or []string
}

func (r *Resource) record(kind ChangeKind, row any) {
	change := Change{Kind: kind, Row: row}
	if variable, ok := row.(*Variable); ok {
		change.Variable = *variable
	}
	r.Changes = append(r.Changes, change)
}

func copyText(value *string) *string {
	if value == nil {
		return nil
	}
	return ptr(*value)
}
