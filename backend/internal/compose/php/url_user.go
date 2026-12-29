package php

// WithoutUser is withUserInfo(”).
func (u URL) WithoutUser() *URL {
	u.user, u.pass = "", nil
	return &u
}
