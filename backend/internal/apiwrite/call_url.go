package apiwrite

// URL is url($path): an address of the web UI on the host of the request.
func (c *Call) URL(path string) string { return requestRoot(c.R) + path }
