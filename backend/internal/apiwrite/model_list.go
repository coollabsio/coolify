package apiwrite

import (
	"slices"
	"strings"
)

// Models are all models by class name.
func Models() []*Model {
	var out []*Model
	for _, m := range models() {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b *Model) int { return strings.Compare(a.Class, b.Class) })
	return out
}
