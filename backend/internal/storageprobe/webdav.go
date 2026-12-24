package storageprobe

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"app/internal/outbound"
)

const propfind = `<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/><d:getcontentlength/><d:getlastmodified/><d:getcontenttype/></d:prop></d:propfind>`

// webdavDisk is WebdavFilesystemAdapter. The base URL is the root.
type webdavDisk struct {
	ctx     context.Context
	client  *outbound.Client
	storage Storage
}

func (d *webdavDisk) close() {}

func (d *webdavDisk) request(method, name string, timeout time.Duration, header map[string]string, body string) (*outbound.Response, error) {
	rule := d.storage.Rule()
	headers := map[string]string{"Authorization": basicAuth(d.storage.Key, d.storage.Secret), "User-Agent": "GuzzleHttp/7"}
	for key, value := range header {
		headers[key] = value
	}
	address, err := url.Parse(strings.TrimRight(d.storage.Endpoint, "/") + "/" + name)
	if err != nil {
		return nil, err
	}
	// An old endpoint can hold a login. curl does not send it, and uses the login of the storage.
	address.User = nil
	return d.client.Do(d.ctx, outbound.Request{Method: method, URL: address.String(), Header: headers, Body: []byte(body),
		Rule: &rule, Redirects: outbound.NoRedirects, Timeout: timeout, ConnectTimeout: 15 * time.Second})
}

func expectSuccess(response *outbound.Response, err error) error {
	if err == nil && !response.Successful() {
		err = fmt.Errorf("The WebDAV server answered with HTTP %d %s.", response.Status, response.Reason)
	}
	return err
}

func (d *webdavDisk) list() error {
	response, err := d.request("PROPFIND", "", 15*time.Second, map[string]string{"Depth": "1", "Content-Type": "application/xml; charset=utf-8"}, propfind)
	found := 0
	if err != nil || response.Status != http.StatusNotFound {
		if err = expectSuccess(response, err); err == nil {
			found, err = countResponses(string(response.Body))
		}
	}
	if err == nil && found == 0 {
		err = errors.New("The directory does not exist on the WebDAV server.")
	}
	if err != nil {
		return wrap("Unable to list contents for '', shallow listing\n\nReason: ", err)
	}
	return nil
}

// countResponses counts the entries of a multistatus document.
func countResponses(document string) (int, error) {
	invalid := errors.New("The WebDAV server returned an invalid PROPFIND response.")
	decoder := xml.NewDecoder(strings.NewReader(document))
	decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }
	count, seen := 0, false
	var open []xml.Name
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			if !seen {
				return 0, invalid
			}
			return count, nil
		}
		if err != nil {
			return 0, invalid
		}
		switch element := token.(type) {
		case xml.StartElement:
			if seen && len(open) == 0 {
				return 0, invalid
			}
			seen = true
			if len(open) > 0 && open[len(open)-1] == (xml.Name{Space: "DAV:", Local: "multistatus"}) && element.Name == (xml.Name{Space: "DAV:", Local: "response"}) {
				count++
			}
			open = append(open, element.Name)
		case xml.EndElement:
			open = open[:len(open)-1]
		}
	}
}

func (d *webdavDisk) write(name string) error {
	if err := expectSuccess(d.request("PUT", name, 60*time.Second, nil, "coolify")); err != nil {
		return wrap("Unable to write file at location: "+name+". ", err)
	}
	return nil
}

func (d *webdavDisk) remove(name string) error {
	return expectSuccess(d.request("DELETE", name, 15*time.Second, nil, ""))
}
