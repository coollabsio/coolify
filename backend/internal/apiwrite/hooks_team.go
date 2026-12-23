package apiwrite

import "errors"

func init() {
	// Team::booted(). The policies stop a member before this check.
	RegisterHook("team", "updating", func(u *Unit, rec *Record) error {
		if u.actor == nil {
			return nil
		}
		member, err := u.Exists("team_user WHERE team_id=$1 AND user_id=$2 AND role='member'", rec.ID(), u.actor.P.UserID)
		if err == nil && member {
			err = errors.New("You are not allowed to update this team.")
		}
		return err
	})
}
