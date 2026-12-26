package routes

import (
	"net/http"
	"strconv"

	"app/handlers/web/account"
	"app/handlers/web/admin"
	"app/handlers/web/auth"
	"app/handlers/web/sources"
	"app/handlers/web/subscription"
	"app/handlers/web/teams"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webimagescan"
	"app/internal/webreply"
)

func webAuthRoutes(app *webauth.App) {
}

// registerOther adds the pages for image scanning, and the subscription pages of a self-hosted instance, which has none.
func registerOther(app *webauth.App) {
	app.Handle("settings.image-scanning", func(c *webauth.Context) (*webauth.Response, error) {
		if !c.User.InstanceAdmin() {
			return c.Redirect(c.Path("dashboard")), nil
		}
		settings, err := webimagescan.Props(c, "instance", nil, false)
		if err != nil {
			return nil, err
		}
		return c.Render("Settings/ImageScanning", inertia.P("title", "Image Scanning | Coolify", "scanSettings", settings))
	})
	app.Handle("team.image-scanning", func(c *webauth.Context) (*webauth.Response, error) {
		layout, err := teams.Layout(c, c.Team)
		if err != nil {
			return nil, err
		}
		settings, err := webimagescan.Props(c, "team", strconv.FormatInt(c.Team.ID, 10), false)
		if err != nil {
			return nil, err
		}
		return c.Render("Team/ImageScanning", inertia.P("title", "Team Image Scanning | Coolify", "teamLayout", layout, "scanSettings", settings))
	})
	app.Handle("GET realtime", account.TestRealtime)
	app.Handle("GET {any}", account.UnknownPath)
}

func registerProfile(app *webauth.App) {
	app.Handle("profile", func(c *webauth.Context) (*webauth.Response, error) { return account.ProfilePage(c, nil, "") })
	app.Handle("profile.update", account.UpdateProfile)
	app.HandleUpload("profile.avatar.store", webreply.PictureLimit, account.StoreAvatar)
	app.Handle("profile.avatar.destroy", account.DestroyAvatar)
	app.Handle("profile.avatar", func(c *webauth.Context) (*webauth.Response, error) {
		return webreply.Picture(c, "user", "avatar", c.User.ID)
	})
	app.Handle("profile.email.request", account.EmailChange(account.RequestEmail))
	app.Handle("profile.email.verify", account.EmailChange(account.VerifyEmail))
	app.Handle("profile.email.resend", account.EmailChange(account.ResendEmail))
	app.Handle("profile.email.cancel", account.EmailChange(account.CancelEmail))
	app.Handle("profile.password.update", account.UpdatePassword)
	app.Handle("profile.passkeys.registered", account.PasskeyRegistered)
	app.Handle("profile.passkeys.rename", account.RenamePasskey)
	app.Handle("profile.destroy", account.Destroy)
}

func registerShell(app *webauth.App) {
	app.Handle("shell.team.switch", account.SwitchTeam)
	app.Handle("shell.list-view", account.SaveListView)
	app.Handle("shell.deployments", account.RunningDeployments)
	app.Handle("shell.feedback", account.Feedback)
	app.Handle("profile.starred-menu-items", account.UpdateStarredMenuItems)
	app.Handle("profile.appearance", account.Appearance)
	app.Handle("profile.appearance.interface", account.UpdateInterface)
	app.Handle("team.select", account.SelectTeam)
	app.Handle("team.select.store", account.StoreTeam)
	app.Handle("admin.index", admin.RootOnly(admin.Index))
	app.Handle("admin.search", admin.RootOnly(admin.Search))
	app.Handle("admin.switch-user", admin.RootOnly(admin.SwitchUser))
	app.Handle("admin.back", admin.RootOnly(admin.Back))
}

// registerCallbacks adds the addresses to which a provider sends the browser back after a setup.
func registerCallbacks(app *webauth.App) {
	app.HandleSlow("GET webhooks/source/github/redirect", sources.GithubRedirect)
	app.HandleSlow("GET webhooks/source/github/install", sources.GithubInstall)
	for _, kind := range []string{"gitlab", "gitea"} {
		app.HandleSlow("GET webhooks/source/"+kind+"/redirect", sources.ProviderOf(kind).Redirect)
	}
}

func registerGithub(app *webauth.App) {
	for _, tab := range []string{"show", "permissions", "resources", "danger"} {
		app.Handle("source.github."+tab, func(c *webauth.Context) (*webauth.Response, error) { return sources.GithubPage(c, tab) })
	}
	app.Handle("source.github.save", sources.UpdateGithub)
	app.Handle("source.github.check-permissions", sources.CheckGithubPermissions)
	app.Handle("source.github.test-connection", sources.TestGithubConnection)
	app.Handle("source.github.sync-name", sources.SyncGithubName)
	app.Handle("source.github.manual", sources.RegisterGithubManually)
	app.Handle("source.github.delete", sources.Github.Destroy)
}

func registerOAuthSources(app *webauth.App) {
	for _, p := range sources.Providers[1:] {
		app.Handle("source."+p.Kind+".show", p.Show)
		app.Handle("source."+p.Kind+".save", p.Update)
		app.Handle("source."+p.Kind+".system-wide", p.UpdateSystemWide)
		app.Handle("source."+p.Kind+".redirect-uri", p.UpdateRedirectURI)
		app.Handle("source."+p.Kind+".test-connection", p.TestConnection)
		app.Handle("source."+p.Kind+".delete", p.Destroy)
	}
}

func registerSources(app *webauth.App) {
	app.Handle("source.all", sources.Index)
	app.Handle("source.create", sources.Store)
	registerGithub(app)
	registerOAuthSources(app)
	registerCallbacks(app)
}

// The pages of the Coolify Cloud subscription. Only an admin of the session team reads or changes it. Cancel and refund ask for
// the password.
func registerSubscription(app *webauth.App) {
	app.Handle("subscription.index", subscription.Index)
	app.Handle("subscription.show", subscription.Show)
	app.Handle("subscription.status", subscription.Status)
	app.Handle("subscription.checkout", subscription.Checkout)
	app.Handle("subscription.portal", subscription.Portal)
	app.Handle("subscription.refund-eligibility", subscription.OnOpenTeam(subscription.RefundEligibility))
	app.Handle("subscription.price-preview", subscription.OnOpenTeam(subscription.PricePreview))
	app.Handle("subscription.quantity", subscription.OnOpenTeam(subscription.UpdateQuantity))
	app.Handle("subscription.refund", subscription.OnOpenTeam(subscription.WithPassword(subscription.Refund)))
	app.Handle("subscription.cancel-now", subscription.OnOpenTeam(subscription.WithPassword(subscription.CancelNow)))
	app.Handle("subscription.cancel-at-period-end", subscription.OnOpenTeam(subscription.WithPassword(subscription.CancelAtPeriodEnd)))
	app.Handle("subscription.resume", subscription.OnOpenTeam(subscription.Resume))
	app.Handle("subscription.delete-team", subscription.DestroyTeam)
}

func registerTeam(app *webauth.App) {
	app.Handle("team.index", func(c *webauth.Context) (*webauth.Response, error) { return teams.Page(c, c.Team, nil, nil) })
	app.Handle("team.update", teams.Update)
	app.HandleUpload("team.avatar.store", webreply.PictureLimit, teams.StoreAvatar)
	app.Handle("team.avatar.destroy", teams.DestroyAvatar)
	app.Handle("team.avatar", teams.Avatar)
	app.Handle("team.member.avatar", teams.MemberAvatar)
	app.Handle("team.member.index", teams.Members)
	app.Handle("team.member.role", teams.UpdateRole)
	app.Handle("team.member.remove", teams.RemoveMember)
	app.Handle("team.member.access", teams.UpdateAccess)
	app.Handle("team.member.invitation-access", teams.CheckInvitationAccess)
	app.Handle("team.member.invite", teams.Invite)
	app.Handle("team.member.invitation.revoke", teams.RevokeInvitation)
	app.Handle("team.audit-log", teams.AuditLog)
	app.Handle("team.admin-view", teams.AdminView)
	app.Handle("team.admin-view.delete", teams.DeleteInstanceUser)
	app.Handle("team.danger-zone", teams.DangerZone)
	app.Handle("team.danger-zone.refresh", teams.RefreshDangerZone)
	app.Handle("team.danger-zone.delete", teams.Destroy)
}

// RegisterAccountTemp adds the routes whose answers a comparison with PHP proves.
func RegisterAccountTemp(app *webauth.App) {
	registerShell(app)
	registerTeam(app)
	registerProfile(app)
	registerSources(app)
	registerSubscription(app)
	registerOther(app)
}

func RegisterSignIn(a *webauth.App) {
	a.Handle("login.store", auth.StoreLogin)
	a.Handle("logout", auth.DestroyLogin)
	a.Handle("two-factor.login.store", auth.StoreTwoFactor)
	a.Handle("password.confirm.store", auth.StoreConfirmation)
	a.Handle("password.confirmation", auth.ConfirmationStatus)
}

func RegisterGuestPages(a *webauth.App) {
	a.Handle("login", auth.Login)
	a.Handle("register", auth.Register)
	a.Handle("password.request", auth.ForgotPassword)
	a.Handle("password.reset", auth.ResetPassword)
	a.Handle("password.confirm", auth.ConfirmPassword)
	a.Handle("two-factor.login", auth.TwoFactorChallenge)
	a.Handle("verify.email", auth.VerifyEmail)
}

func RegisterInvitations(a *webauth.App) {
	a.Handle("auth.link", auth.MagicLink)
	a.Handle("auth.link.accept", auth.AcceptMagicLink)
	a.Handle("team.invitation.show", auth.Invitation)
	a.Handle("team.invitation.accept", auth.AcceptInvitation)
}

func RegisterOAuth(a *webauth.App) {
	a.Handle("auth.redirect", auth.StartOAuth)
	a.Handle("auth.callback", auth.FinishOAuth)
}

func RegisterPasskeys(a *webauth.App) {
	a.Handle("passkey.login-options", func(c *webauth.Context) (*webauth.Response, error) { return auth.AskForPasskey(c, nil) })
	a.Handle("passkey.login", auth.PasskeyLogin)
	a.Handle("passkey.confirm-options", func(c *webauth.Context) (*webauth.Response, error) { return auth.AskForPasskey(c, c.User) })
	a.Handle("passkey.confirm", auth.PasskeyConfirm)
	a.Handle("passkey.registration-options", auth.AskForNewPasskey)
	a.Handle("passkey.store", auth.StorePasskey)
	a.Handle("passkey.destroy", auth.DestroyPasskey)
	a.Handle("profile.passkeys.confirm", func(c *webauth.Context) (*webauth.Response, error) {
		// RequirePassword ran before this handler.
		c.Session.Flash("status", "passkey-add")
		page := c.Path("profile")
		if ui := c.Query("ui"); ui == "livewire" || ui == "svelte" {
			page += "?ui=" + ui
		}
		return c.Redirect(page), nil
	})
	a.Handle("profile.passkeys.destroy", auth.RemovePasskey)
}

func RegisterAccounts(a *webauth.App) {
	a.Handle("register.store", auth.StoreRegistration)
	a.Handle("password.forgot", auth.SendResetLink)
	a.Handle("password.update", auth.StoreReset)
	a.Handle("user-password.update", auth.UpdatePassword)
	a.Handle("auth.force-password-reset", auth.ForcedReset)
	a.Handle("auth.force-password-reset.store", auth.StoreForcedReset)
	a.Handle("verify.resend", auth.ResendVerification)
	a.Handle("verify.verify", auth.ConfirmEmail)
}

func RegisterTwoFactor(a *webauth.App) {
	a.Handle("two-factor.enable", func(c *webauth.Context) (*webauth.Response, error) {
		if err := c.EnableTwoFactor(c.Input.Bool("force")); err != nil {
			return nil, err
		}
		if !c.User.TwoFactor {
			c.Session.Forget("two_factor_confirming_at")
		}
		return auth.Fortified(c, http.StatusOK, "two-factor-authentication-enabled"), nil
	})
	a.Handle("two-factor.confirm", auth.ConfirmTwoFactor)
	a.Handle("two-factor.disable", func(c *webauth.Context) (*webauth.Response, error) {
		if err := c.DisableTwoFactor(); err != nil {
			return nil, err
		}
		return auth.Fortified(c, http.StatusOK, "two-factor-authentication-disabled"), nil
	})
	a.Handle("two-factor.regenerate-recovery-codes", func(c *webauth.Context) (*webauth.Response, error) {
		if err := c.NewRecoveryCodes(); err != nil {
			return nil, err
		}
		return auth.Fortified(c, http.StatusOK, "recovery-codes-generated"), nil
	})
	a.Handle("two-factor.qr-code", auth.QRCode)
	a.Handle("two-factor.secret-key", auth.SecretKey)
	a.Handle("two-factor.recovery-codes", func(c *webauth.Context) (*webauth.Response, error) {
		codes, err := c.RecoveryCodes()
		if err != nil {
			return nil, err
		}
		return c.JSON(http.StatusOK, codes)
	})
	a.Handle("two-factor.required", auth.RequiredTwoFactor)
	a.Handle("two-factor.required.switch-team", auth.LeaveForTeam)
	a.Handle("profile.two-factor", auth.ChangeTwoFactor)
}
