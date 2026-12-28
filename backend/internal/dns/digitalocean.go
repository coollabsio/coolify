package dns

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/internal/phpvalue"
)

const (
	digitalOceanAPI = "https://api.digitalocean.com/v2"
	digitalOceanTTL = 300
)

// digitalOcean has no record comments. The ownership comment is in a TXT record
// next to the record, with the value `<comment> id=<record id>`.
type digitalOcean struct{ client }

func (c digitalOcean) zones() ([]remoteZone, error) {
	var zones []remoteZone
	url, more := digitalOceanAPI+"/domains?per_page=200", true
	for more {
		r, err := c.get(url, 0)
		if err != nil {
			return nil, err
		}
		if err := c.check(r, "DigitalOcean domains could not be synchronized."); err != nil {
			return nil, err
		}
		for _, item := range r.items("domains") {
			name := apiwrite.String(phpvalue.Dig(item, "name"))
			zones = append(zones, remoteZone{name, name, nil, nil})
		}
		url, more = r.at("links.pages.next").(string)
	}
	return zones, nil
}

func (digitalOcean) check(r *reply, message string) error {
	if r.Successful() {
		return nil
	}
	switch r.Status {
	case 401:
		message = "The DigitalOcean token is not valid. Create a new personal access token."
	case 403:
		message = "The DigitalOcean token needs the domain read, create, update, and delete scopes."
	case 429:
		message = "The DigitalOcean API rate limit is reached. Try again later."
	}
	return &Error{message}
}

func (digitalOcean) url(z *Zone, id string) string {
	url := digitalOceanAPI + "/domains/" + z.ProviderID + "/records"
	if id != "" {
		url += "/" + id
	}
	return url
}

func (c digitalOcean) named(z *Zone, hostname, kind string, timeout time.Duration) ([]*phpvalue.Map, error) {
	r, err := c.get(c.url(z, "")+query("name", hostname, "type", kind, "per_page", "200"), timeout)
	if err != nil {
		return nil, err
	}
	if err := c.check(r, "DigitalOcean DNS records could not be checked."); err != nil {
		return nil, err
	}
	var records []*phpvalue.Map
	for _, item := range r.items("domain_records") {
		if record, ok := item.(*phpvalue.Map); ok {
			records = append(records, record)
		}
	}
	return records, nil
}

func (c digitalOcean) mark(z *Zone, hostname, kind string, timeout time.Duration) (*phpvalue.Map, error) {
	name, err := ownershipName(z, hostname, kind)
	if err != nil {
		return nil, err
	}
	records, err := c.named(z, name, "TXT", timeout)
	if err != nil || len(records) == 0 {
		return nil, err
	}
	return records[0], nil
}

func (c digitalOcean) list(z *Zone, hostname, kind string, timeout time.Duration) ([]Remote, error) {
	records, err := c.named(z, hostname, kind, timeout)
	if err != nil {
		return nil, err
	}
	marks := map[string]*phpvalue.Map{}
	var out []Remote
	for _, record := range records {
		name := text(record, "type", "")
		if _, found := marks[name]; !found {
			if marks[name], err = c.mark(z, hostname, name, timeout); err != nil {
				return nil, err
			}
		}
	}
	for _, record := range records {
		out = append(out, c.remote(z, record, marks[text(record, "type", "")]))
	}
	return out, nil
}

func (digitalOcean) remote(z *Zone, record, mark *phpvalue.Map) Remote {
	kind := text(record, "type", "")
	out := Remote{ID: text(record, "id", ""), Type: kind, Name: absoluteName(z, text(record, "name", "@")),
		Content: shownValue(kind, text(record, "data", "")), TTL: optionalInt(record.Get("ttl"))}
	data := strings.Trim(text(mark, "data", ""), `"`)
	if comment, ok := strings.CutSuffix(data, " id="+text(record, "id", "")); ok && comment != "" {
		out.Comment = &comment
	}
	return out
}

func (c digitalOcean) find(z *Zone, id string) (*Remote, error) {
	r, err := c.get(c.url(z, id), 0)
	if err != nil || r.Status == 404 {
		return nil, err
	}
	const message = "DigitalOcean DNS records could not be checked."
	if err := c.check(r, message); err != nil {
		return nil, err
	}
	record, ok := r.at("domain_record").(*phpvalue.Map)
	if !ok {
		return nil, &Error{message}
	}
	mark, err := c.mark(z, absoluteName(z, text(record, "name", "")), text(record, "type", ""), 0)
	if err != nil {
		return nil, err
	}
	out := c.remote(z, record, mark)
	return &out, nil
}

func (c digitalOcean) create(z *Zone, kind, hostname, content string, _ bool, comment string) (string, error) {
	return c.insert(z, kind, hostname, content, &comment, digitalOceanTTL)
}

func (c digitalOcean) insert(z *Zone, kind, hostname, content string, comment *string, ttl any) (string, error) {
	const message = "DigitalOcean could not create the DNS record."
	r, err := c.do(http.MethodPost, c.url(z, ""), apiwrite.M("type", kind, "name", relativeName(z, hostname), "data", recordValue(kind, content), "ttl", ttl), 0)
	if err != nil {
		return "", err
	}
	if err := c.check(r, message); err != nil {
		return "", err
	}
	found := r.at("domain_record.id")
	if found == nil {
		return "", &Error{message}
	}
	id := apiwrite.String(found)
	if comment == nil {
		return id, nil
	}
	if err := c.writeMark(z, hostname, kind, id, *comment); err != nil {
		return "", c.removeUnmarked(z, kind, hostname, id, err)
	}
	return id, nil
}

// removeUnmarked deletes a new record whose ownership TXT record failed. It
// returns the cause, or names a record that the user must delete.
func (c digitalOcean) removeUnmarked(z *Zone, kind, hostname, id string, cause error) error {
	r, err := c.do(http.MethodDelete, c.url(z, id), nil, 0)
	if err == nil && (r.Successful() || r.Status == 404) {
		return cause
	}
	var connection *outbound.ConnectionError
	if err != nil && !errors.As(err, &connection) {
		return err
	}
	return &Error{fmt.Sprintf("%s The new %s record %s (id %s) could not be deleted. Delete it in DigitalOcean.", cause, kind, hostname, id)}
}

func (c digitalOcean) writeMark(z *Zone, hostname, kind, id, comment string) error {
	existing, err := c.mark(z, hostname, kind, 0)
	if err != nil {
		return err
	}
	data := comment + " id=" + id
	var r *reply
	if existing == nil {
		name, err := ownershipName(z, hostname, kind)
		if err != nil {
			return err
		}
		r, err = c.do(http.MethodPost, c.url(z, ""), apiwrite.M("type", "TXT", "name", relativeName(z, name), "data", data, "ttl", digitalOceanTTL), 0)
		if err != nil {
			return err
		}
	} else if r, err = c.do(http.MethodPatch, c.url(z, text(existing, "id", "")), apiwrite.M("data", data), 0); err != nil {
		return err
	}
	return c.check(r, "DigitalOcean could not write the ownership TXT record.")
}

// update deletes and creates the record again for a new type, because
// DigitalOcean cannot change the type.
func (c digitalOcean) update(z *Zone, remote Remote, kind, content string, _ bool) (string, error) {
	if remote.Type == kind {
		r, err := c.do(http.MethodPatch, c.url(z, remote.ID), apiwrite.M("data", recordValue(kind, content)), 0)
		if err != nil {
			return "", err
		}
		return remote.ID, c.check(r, "DigitalOcean could not replace the conflicting DNS record.")
	}
	if _, err := c.remove(z, remote); err != nil {
		return "", err
	}
	ttl := remote.TTL
	if ttl == nil {
		ttl = digitalOceanTTL
	}
	id, err := c.insert(z, kind, remote.Name, content, remote.Comment, ttl)
	if err == nil {
		return id, nil
	}
	restored, failed := c.insert(z, remote.Type, remote.Name, remote.Content, remote.Comment, ttl)
	if failed != nil {
		return "", &Error{"DigitalOcean could not replace the conflicting DNS record or restore the old DNS record."}
	}
	return "", &restoredError{err, restored}
}

func (c digitalOcean) remove(z *Zone, remote Remote) (bool, error) {
	r, err := c.do(http.MethodDelete, c.url(z, remote.ID), nil, 0)
	if err != nil {
		return false, err
	}
	if r.Status != 404 {
		if err := c.check(r, "DigitalOcean could not delete the DNS record."); err != nil {
			return false, err
		}
	}
	if remote.Comment != nil {
		mark, err := c.mark(z, remote.Name, remote.Type, 0)
		if err != nil {
			return false, err
		}
		if mark != nil {
			if _, err := c.do(http.MethodDelete, c.url(z, text(mark, "id", "")), nil, 0); err != nil {
				return false, err
			}
		}
	}
	return r.Status != 404, nil
}
