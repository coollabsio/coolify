package apiwrite

import "fmt"

func init() {
	// GithubApp::booted(). PHP clears the mark for a new App or a changed key.
	// Clearing it on every save only makes PHP compute the same answer again.
	RegisterHook("github_app", "saved", func(u *Unit, rec *Record) error {
		u.ForgetCache(fmt.Sprintf("team:%d:has-weak-private-keys", Int(rec.Raw("team_id"))))
		return nil
	})
}
