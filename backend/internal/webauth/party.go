package webauth

import (
	"database/sql"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// RelyingParty is the domain and the origins that passkeys belong to.
type RelyingParty struct {
	Id      string
	Origins []string
}

// RelyingParty is PasskeyRelyingParty::resolve(). It is nil when the instance has no passkeys, or this address cannot have them.
func (c *Context) RelyingParty() (*RelyingParty, error) {
	settings, err := c.Settings()
	if err != nil || !settings.Passkeys {
		return nil, err
	}
	host := Hostname(c.HostTemp)
	for _, address := range []string{settings.FQDN, Setting("APP_URL", "http://localhost")} {
		u, err := url.Parse(address)
		if err != nil || !strings.EqualFold(u.Scheme, "https") || strings.ToLower(u.Hostname()) != host {
			continue
		}
		if _, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
			continue
		}
		party := &RelyingParty{host, []string{"https://" + host}}
		if u.Port() != "" {
			party.Origins[0] += ":" + u.Port()
		} else if port := strings.TrimPrefix(c.HostTemp, host); port != "" && port != ":80" && port != ":443" {
			// The stored domain has no port.
			party.Origins = append(party.Origins, "https://"+host+port)
		}
		return party, nil
	}
	if host == "localhost" {
		return &RelyingParty{host, []string{c.Root()}}, nil
	}
	return nil, nil
}

func MissingPasskey(id string) error {
	return &Abort{Status: http.StatusNotFound, Message: `No query results for model [Laravel\Passkeys\Passkey] ` + id}
}

// PasskeyOwner is the user of the passkey in the address.
func (c *Context) PasskeyOwner() (id, owner int64, err error) {
	id, err = strconv.ParseInt(c.Params["passkey"], 10, 64)
	if err == nil {
		err = c.App.DB.QueryRowContext(c, `SELECT user_id FROM passkeys WHERE id=$1`, id).Scan(&owner)
	}
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, strconv.ErrSyntax) || errors.Is(err, strconv.ErrRange) {
		err = MissingPasskey(c.Params["passkey"])
	}
	return id, owner, err
}
