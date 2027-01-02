package dns

import (
	"fmt"
	"net/http"
	"time"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

const cloudflareAPI = "https://api.cloudflare.com/client/v4"

type cloudflare struct{ client }

func (c cloudflare) zones() ([]remoteZone, error) {
	var zones []remoteZone
	for page, total := int64(1), int64(1); page <= total; page++ {
		r, err := c.get(fmt.Sprintf("%s/zones?page=%d&per_page=50", cloudflareAPI, page), 0)
		if err != nil {
			return nil, err
		}
		if r.Status == 403 {
			return nil, &Error{"The Cloudflare token needs the Zone → Zone → Read permission."}
		}
		if !r.Successful() || r.at("success") != true {
			return nil, &Error{"Cloudflare zones could not be synchronized."}
		}
		for _, item := range r.items("result") {
			zones = append(zones, remoteZone{apiwrite.String(phpvalue.Dig(item, "id")), apiwrite.String(phpvalue.Dig(item, "name")), phpvalue.Dig(item, "account.id"), phpvalue.Dig(item, "account.name")})
		}
		total = 1
		if pages := r.at("result_info.total_pages"); pages != nil {
			total = max(1, apiwrite.Int(pages))
		}
	}
	return zones, nil
}

func (c cloudflare) check(r *reply, message string) error {
	if r.Status == 403 {
		return &Error{"The Cloudflare token needs the Zone → DNS → Edit permission."}
	}
	if !r.Successful() {
		return &Error{message}
	}
	return nil
}

func (cloudflare) url(z *Zone, id string) string {
	url := cloudflareAPI + "/zones/" + z.ProviderID + "/dns_records"
	if id != "" {
		url += "/" + id
	}
	return url
}

func (c cloudflare) list(z *Zone, hostname, kind string, timeout time.Duration) ([]Remote, error) {
	r, err := c.get(c.url(z, "")+query("type", kind, "name", hostname, "per_page", "100"), timeout)
	if err != nil {
		return nil, err
	}
	if err := c.check(r, "Cloudflare DNS records could not be checked."); err != nil {
		return nil, err
	}
	var out []Remote
	for _, item := range r.items("result") {
		if remote, ok := item.(*phpvalue.Map); ok {
			out = append(out, c.remote(remote, hostname, kind))
		}
	}
	return out, nil
}

func (cloudflare) remote(m *phpvalue.Map, hostname, kind string) Remote {
	out := Remote{ID: text(m, "id", ""), Type: text(m, "type", kind), Name: phpvalue.ASCIILower(text(m, "name", hostname)), TTL: optionalInt(m.Get("ttl"))}
	out.Content, _ = m.Get("content").(string)
	if comment, ok := m.Get("comment").(string); ok {
		out.Comment = &comment
	}
	return out
}

func (c cloudflare) find(z *Zone, id string) (*Remote, error) {
	r, err := c.get(c.url(z, id), 0)
	if err != nil || r.Status == 404 {
		return nil, err
	}
	remote, ok := r.at("result").(*phpvalue.Map)
	if !r.Successful() || !ok {
		return nil, &Error{"Cloudflare DNS records could not be checked."}
	}
	out := c.remote(remote, "", "")
	return &out, nil
}

func (c cloudflare) create(z *Zone, kind, hostname, content string, proxied bool, comment string) (string, error) {
	r, err := c.do(http.MethodPost, c.url(z, ""), apiwrite.M("type", kind, "name", hostname, "content", content, "ttl", 1, "proxied", proxied, "comment", comment), 0)
	if err != nil {
		return "", err
	}
	if err := c.check(r, "Cloudflare could not create the DNS record."); err != nil {
		return "", err
	}
	id, ok := r.at("result.id").(string)
	if !ok {
		return "", &Error{"Cloudflare could not create the DNS record."}
	}
	return id, nil
}

func (c cloudflare) update(z *Zone, remote Remote, kind, content string, proxied bool) (string, error) {
	changes := apiwrite.M("content", content)
	if remote.Type != kind {
		changes.Set("type", kind)
	}
	if proxied {
		changes.Set("proxied", true)
	}
	r, err := c.do(http.MethodPatch, c.url(z, remote.ID), changes, 0)
	if err != nil {
		return "", err
	}
	return remote.ID, c.check(r, "Cloudflare could not replace the conflicting DNS record.")
}

func (c cloudflare) remove(z *Zone, remote Remote) (bool, error) {
	r, err := c.do(http.MethodDelete, c.url(z, remote.ID), nil, 0)
	if err != nil || r.Status == 404 {
		return false, err
	}
	return true, c.check(r, "Cloudflare could not delete the DNS record.")
}
