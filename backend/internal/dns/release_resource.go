package dns

import "app/internal/apiwrite"

// Released is a hostname whose reference was released.
type Released struct {
	Hostname string
	Result   Result
}

// ReleaseOf releases the records that a live resource references, except those of the hostname except, and deletes them
// when nothing else uses them. An error of one record counts as Failed.
func (m *Manager) ReleaseOf(rec *apiwrite.Record, team int64, except string) ([]Released, error) {
	keys := []Key{KeyOf(rec)}
	records, err := m.referencing(keys, "team_id=$2 AND ($3='' OR name<>$3)", team, except)
	if err != nil {
		return nil, err
	}
	out := []Released{}
	for _, record := range records {
		result, err := m.release(record, keys, true, nil)
		if err != nil {
			if m.u.Ctx.Err() != nil {
				return nil, err
			}
			result = Failed
		}
		out = append(out, Released{record.Text("name"), result})
	}
	return out, nil
}
