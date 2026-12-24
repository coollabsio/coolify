package apiwrite

import "slices"

// looselySame is $a == $b of PHP for JSON objects, which ignores the order of the keys. Other values are never the same.
func looselySame(a, b any) bool {
	one, first := a.(*Map)
	two, second := b.(*Map)
	return first && second && one.Len() == two.Len() && !slices.ContainsFunc(one.Keys(), func(key string) bool {
		x, y := one.Get(key), two.Get(key)
		if _, nested := x.(*Map); nested {
			return !looselySame(x, y)
		}
		return !two.Has(key) || !looseEqual(x, y)
	})
}
