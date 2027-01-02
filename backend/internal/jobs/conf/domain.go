package conf

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/sqltext"
)

func init() {
	live.Register("CheckDomainDnsJob", checkDomain, live.Options{Tries: 1, Timeout: 30 * time.Second, Failed: checkDomainFailed})
}

type checkArgs struct {
	Resource   handoff.ModelRef  `json:"resource"`
	StatusKey  string            `json:"statusKey"`
	URL        string            `json:"url"`
	Server     *handoff.ModelRef `json:"server"`
	ExpectedIP *string           `json:"expectedIp"`
	CheckID    string            `json:"checkId"`
	Skip       bool              `json:"skipForMultipleServers"`
}

var checkedModels = map[string]string{"Application": "application", "ApplicationPreview": "application_preview", "ServiceApplication": "service_application"}

func checkDomain(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args checkArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		found := false
		if kind := checkedModels[args.Resource.Model]; kind != "" {
			var err error
			// SerializesModels also restores a deleted model.
			if found, err = u.Exists(sqltext.Name(apiwrite.ModelOf(kind).Table)+" WHERE id=$1", args.Resource.ID); err != nil {
				return err
			}
		}
		if !found {
			return live.ErrMissingModel
		}
		check := dns.Check{URL: args.URL, ExpectedIP: args.ExpectedIP, SkipForMultipleServers: args.Skip, Timeout: 5 * time.Second}
		if args.Server != nil {
			check.Server = &dns.Target{ID: args.Server.ID}
			err := u.Tx.QueryRowContext(ctx, "SELECT team_id,ip FROM servers WHERE id=$1", args.Server.ID).Scan(&check.Server.Team, &check.Server.IP)
			if err != nil {
				return live.Missing(err)
			}
		}
		result, err := dns.New(u).CheckDomain(check)
		if err != nil {
			return err
		}
		return args.store(u, result)
	})
}

func checkDomainFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	var args checkArgs
	if err := json.Unmarshal(raw, &args); err != nil || errors.Is(cause, live.ErrMissingModel) {
		return err
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		return args.store(u, dns.Status("failed", "Could not validate DNS for this domain.", args.ExpectedIP, d.Now()))
	})
}

// store keeps the result unless a newer check of the domain started.
func (a checkArgs) store(u *apiwrite.Unit, result *apiwrite.Map) error {
	rec, err := u.Load(checkedModels[a.Resource.Model], "id=$1", a.Resource.ID)
	if err != nil || rec == nil {
		return err
	}
	statuses, _ := rec.Get("domain_dns_statuses").(*apiwrite.Map)
	current := statuses.Child(a.StatusKey)
	if current.Get("status") != "checking" || current.Get("check_id") != a.CheckID {
		return nil
	}
	statuses.Set(a.StatusKey, result)
	if err := rec.Set("domain_dns_statuses", statuses); err != nil {
		return err
	}
	// The save hooks of these models only follow other columns.
	return u.SaveQuietly(rec)
}
