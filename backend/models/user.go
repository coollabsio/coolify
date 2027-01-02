package models

import "time"

// User is a row of users.
type User struct {
	ID                           int64      `db:"id" json:"id"`
	Name                         string     `db:"name" json:"name"`
	Email                        string     `db:"email" json:"email"`
	EmailVerifiedAt              *time.Time `db:"email_verified_at" json:"email_verified_at"`
	Password                     *string    `db:"password" json:"-"`
	RememberToken                *string    `db:"remember_token" json:"-"`
	CreatedAt                    *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                    *time.Time `db:"updated_at" json:"updated_at"`
	TwoFactorSecret              *string    `db:"two_factor_secret" json:"-"`
	TwoFactorRecoveryCodes       *string    `db:"two_factor_recovery_codes" json:"-"`
	TwoFactorConfirmedAt         *time.Time `db:"two_factor_confirmed_at" json:"two_factor_confirmed_at"`
	ForcePasswordReset           bool       `db:"force_password_reset" json:"force_password_reset"`
	MarketingEmails              bool       `db:"marketing_emails" json:"marketing_emails"`
	PendingEmail                 *string    `db:"pending_email" json:"pending_email"`
	EmailChangeCode              *string    `db:"email_change_code" json:"email_change_code"`
	EmailChangeCodeExpiresAt     *time.Time `db:"email_change_code_expires_at" json:"email_change_code_expires_at"`
	AvatarPath                   *string    `db:"avatar_path" json:"avatar_path"`
	AvatarStorageType            *string    `db:"avatar_storage_type" json:"avatar_storage_type"`
	AvatarS3StorageID            *int64     `db:"avatar_s3_storage_id" json:"avatar_s3_storage_id"`
	CurrentTeamID                *int64     `db:"current_team_id" json:"current_team_id"`
	CreatedBeforeOAuthIdentities bool       `db:"created_before_oauth_identities" json:"-"`
	StarredMenuItems             *JSON      `db:"starred_menu_items" json:"starred_menu_items"`
	CreatedByInvitation          bool       `db:"created_by_invitation" json:"-"`
}

func (User) TableName() string  { return "users" }
func (User) RecordKind() string { return "user" }
