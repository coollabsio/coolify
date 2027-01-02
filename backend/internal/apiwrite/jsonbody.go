package apiwrite

// JSONBody is validateIncomingRequest() and then $request->json()->all(): the
// fields of the body without the query fields.
func (c *Call) JSONBody() (Input, error) {
	in, err := c.Body()
	if err != nil {
		return in, err
	}
	sent, err := c.json()
	if err != nil {
		return in, err
	}
	return in.Only(fields(sent).Keys()...), nil
}
