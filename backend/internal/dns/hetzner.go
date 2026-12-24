package dns

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

const (
	hetznerAPI        = "https://api.hetzner.cloud/v1"
	hetznerActionWait = 30 // seconds
)

// hetzner stores record sets of up to 50 values. The ID of one value is
// `name/type/value`, and each value has its own comment.
type hetzner struct{ client }

func (c hetzner) zones() ([]remoteZone, error) {
	var zones []remoteZone
	for page, more := int64(1), true; more; {
		r, err := c.get(fmt.Sprintf("%s/zones?page=%d&per_page=50", hetznerAPI, page), 0)
		if err != nil {
			return nil, err
		}
		if err := c.check(r, "Hetzner DNS zones could not be synchronized."); err != nil {
			return nil, err
		}
		for _, item := range r.items("zones") {
			if mode := dig(item, "mode"); mode == nil || mode == "primary" {
				zones = append(zones, remoteZone{apiwrite.String(dig(item, "id")), apiwrite.String(dig(item, "name")), nil, nil})
			}
		}
		page, more = r.at("meta.pagination.next_page").(int64)
	}
	return zones, nil
}

func (hetzner) check(r *reply, message string) error {
	switch {
	case r.Successful():
		return nil
	case r.Status == 401:
		message = "The Hetzner token is not valid. Create a new API token in the Hetzner Console."
	case r.Status == 403:
		message = "The Hetzner token needs the Read & Write permission."
	case r.at("error.code") == "incorrect_zone_mode":
		message = "The Hetzner zone is not in primary mode, so Coolify cannot change its records."
	case r.Status == 429:
		message = "The Hetzner API rate limit is reached. Try again later."
	}
	return &Error{message}
}

func (hetzner) url(z *Zone, id string) string {
	url := hetznerAPI + "/zones/" + z.ProviderID + "/rrsets"
	if id != "" {
		parts := strings.Split(id, "/")
		url += "/" + strings.Join(parts[:min(2, len(parts))], "/")
	}
	return url
}

func (c hetzner) list(z *Zone, hostname, kind string, timeout time.Duration) ([]Remote, error) {
	r, err := c.get(c.url(z, "")+query("name", relativeName(z, hostname), "type", kind, "per_page", "50"), timeout)
	if err != nil {
		return nil, err
	}
	if err := c.check(r, "Hetzner DNS records could not be checked."); err != nil {
		return nil, err
	}
	var out []Remote
	for _, item := range r.items("rrsets") {
		if set, ok := item.(*phpvalue.Map); ok {
			out = append(out, c.values(z, set)...)
		}
	}
	return out, nil
}

func (hetzner) values(z *Zone, set *phpvalue.Map) []Remote {
	name, kind := text(set, "name", ""), text(set, "type", "")
	records, _ := set.Get("records").([]any)
	var out []Remote
	for _, item := range records {
		record, _ := item.(*phpvalue.Map)
		value, ok := record.Get("value").(string)
		if !ok {
			continue
		}
		remote := Remote{ID: hetznerID(name, kind, value), Type: kind, Name: absoluteName(z, name), Content: shownValue(kind, value), TTL: optionalInt(set.Get("ttl"))}
		if comment, _ := record.Get("comment").(string); comment != "" {
			remote.Comment = &comment
		}
		out = append(out, remote)
	}
	return out
}

// hetznerID writes the value in one form, so the ID does not depend on how
// Hetzner or Coolify writes it.
func hetznerID(name, kind, value string) string {
	value = phpvalue.Trim(value)
	if ip, err := netip.ParseAddr(value); err == nil && ip.Zone() == "" {
		value = ip.String()
	} else {
		value = Normalize(value)
	}
	return name + "/" + kind + "/" + value
}

func (c hetzner) find(z *Zone, id string) (*Remote, error) {
	r, err := c.get(c.url(z, id), 0)
	if err != nil || r.Status == 404 {
		return nil, err
	}
	if err := c.check(r, "Hetzner DNS records could not be checked."); err != nil {
		return nil, err
	}
	if set, ok := r.at("rrset").(*phpvalue.Map); ok {
		for _, remote := range c.values(z, set) {
			if remote.ID == id {
				return &remote, nil
			}
		}
	}
	return nil, nil
}

// change sends a request that starts an action, and waits for its success. So
// Coolify never records an unconfirmed change.
func (c hetzner) change(url string, body any, message string) (*reply, error) {
	r, err := c.do(http.MethodPost, url, body, 0)
	if err != nil {
		return nil, err
	}
	if err := c.check(r, message); err != nil {
		return r, err
	}
	action := r.at("action")
	for waited := 0; dig(action, "status") == "running" && waited < hetznerActionWait; waited++ {
		if err := c.u.HTTP.Sleep(c.u.Ctx, time.Second); err != nil {
			return r, err
		}
		poll, err := c.get(hetznerAPI+"/zones/actions/"+apiwrite.String(dig(action, "id")), 0)
		if err != nil {
			return r, err
		}
		if err := c.check(poll, "Hetzner could not report the state of the DNS change."); err != nil {
			return r, err
		}
		action = poll.at("action")
	}
	switch dig(action, "status") {
	case "success":
		return r, nil
	case "error":
		cause := dig(action, "error.message")
		if cause == nil {
			cause = "unknown error"
		}
		return r, &Error{"Hetzner could not apply the DNS change: " + apiwrite.String(cause) + "."}
	case "running":
		return r, &Error{fmt.Sprintf("Hetzner did not finish the DNS change in %d seconds. Check the record in the Hetzner Console.", hetznerActionWait)}
	}
	return r, &Error{"Hetzner did not report the state of the DNS change."}
}

func commentText(comment *string) string {
	if comment == nil {
		return ""
	}
	return *comment
}

func (c hetzner) create(z *Zone, kind, hostname, content string, _ bool, comment string) (string, error) {
	name := relativeName(z, hostname)
	records := []any{apiwrite.M("value", recordValue(kind, content), "comment", comment)}
	_, err := c.change(c.url(z, ""), apiwrite.M("name", name, "type", kind, "records", records), "Hetzner could not create the DNS record.")
	return hetznerID(name, kind, content), err
}

func (c hetzner) update(z *Zone, remote Remote, kind, content string, _ bool) (string, error) {
	const message = "Hetzner could not replace the conflicting DNS record."
	name := relativeName(z, remote.Name)
	records := []any{apiwrite.M("value", recordValue(kind, content), "comment", commentText(remote.Comment))}
	if remote.Type == kind {
		_, err := c.change(c.url(z, remote.ID)+"/actions/set_records", apiwrite.M("records", records), message)
		return hetznerID(name, kind, content), err
	}
	// A CNAME cannot exist next to other types, so the old value goes first and
	// comes back when the new one fails.
	if _, err := c.remove(z, remote); err != nil {
		return "", err
	}
	if _, err := c.change(c.url(z, ""), apiwrite.M("name", name, "type", kind, "ttl", remote.TTL, "records", records), message); err != nil {
		old := []any{apiwrite.M("value", recordValue(remote.Type, remote.Content), "comment", commentText(remote.Comment))}
		if _, failed := c.change(c.url(z, remote.ID)+"/actions/add_records", apiwrite.M("ttl", remote.TTL, "records", old),
			"Hetzner could not replace the conflicting DNS record or restore the old DNS record."); failed != nil {
			return "", failed
		}
		return "", err
	}
	return hetznerID(name, kind, content), nil
}

// remove takes only this value out of its record set. Hetzner deletes the set
// when it has no values left.
func (c hetzner) remove(z *Zone, remote Remote) (bool, error) {
	records := []any{apiwrite.M("value", recordValue(remote.Type, remote.Content))}
	r, err := c.change(c.url(z, remote.ID)+"/actions/remove_records", apiwrite.M("records", records), "Hetzner could not delete the DNS record.")
	if r != nil && r.Status == 404 {
		return false, nil
	}
	return err == nil, err
}
