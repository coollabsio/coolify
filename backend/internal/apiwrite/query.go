package apiwrite

// Query is $request->query(): the query fields without the body.
func (c *Call) Query() (Input, error) { return c.merge(M()) }
