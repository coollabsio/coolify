package webauth

// WantsJSON is $request->wantsJson().
func (c *Context) WantsJSON() bool { return c.wantsJSON() }

// ExpectsJSON is $request->expectsJson().
func (c *Context) ExpectsJSON() bool { return c.expectsJSON() }
