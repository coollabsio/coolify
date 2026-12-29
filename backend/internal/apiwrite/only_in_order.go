package apiwrite

// OnlyInOrder is $request->only($fields), in the order of the list.
func OnlyInOrder(in Input, fields []string) Input {
	out := M()
	for _, field := range fields {
		if in.Has(field) {
			out.Set(field, in.Get(field))
		}
	}
	return Input{Map: out}
}
