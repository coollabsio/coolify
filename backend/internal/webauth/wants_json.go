package webauth

// WantsJSON is $request->wantsJson().
func (c *Context) WantsJSON() bool { return c.wantsJSON() }
