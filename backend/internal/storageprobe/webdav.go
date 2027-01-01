package storageprobe

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"app/internal/outbound"
)

// maxListing is the limit of an answer. The listing of a directory with many backups is long, and it is XML, which needs
// no more memory after its decoding.
const maxListing = 64 << 20

const propfind = `<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/><d:getcontentlength/><d:getlastmodified/><d:getcontenttype/></d:prop></d:propfind>`

// webdavDisk is WebdavFilesystemAdapter. The base URL is the root.
type webdavDisk struct {
	ctx     context.Context
	client  *outbound.Client
	storage Storage
}

func (d *webdavDisk) close() {}

func (d *webdavDisk) request(method, name string, timeout time.Duration, header map[string]string, body string) (*outbound.Response, error) {
	return d.send(method, name, header, outbound.Request{Body: []byte(body), Timeout: timeout, MaxBytes: maxListing})
}

func (d *webdavDisk) send(method, name string, header map[string]string, r outbound.Request) (*outbound.Response, error) {
	rule := d.storage.Rule()
	headers := map[string]string{"Authorization": basicAuth(d.storage.Key, d.storage.Secret), "User-Agent": "GuzzleHttp/7"}
	for key, value := range header {
		headers[key] = value
	}
	base, err := url.Parse(strings.TrimRight(d.storage.Endpoint, "/") + "/")
	if err != nil {
		return nil, err
	}
	// Guzzle resolves the name against the endpoint, so an old endpoint with a query keeps it only for the directory.
	address, err := base.Parse(encodePath(name))
	if err != nil {
		return nil, err
	}
	address.Fragment, address.RawFragment = "", ""
	// An old endpoint can hold a login. curl does not send it, and uses the login of the storage.
	address.User = nil
	r.Method, r.URL, r.Header, r.Rule, r.Redirects, r.ConnectTimeout = method, address.String(), headers, &rule, outbound.NoRedirects, 15*time.Second
	return d.client.Do(d.ctx, r)
}

func (d *webdavDisk) download(name string, to io.Writer, size int64) error {
	return expectSuccess(d.send("GET", name, nil, outbound.Request{Sink: to, MaxBytes: size, Timeout: stallTime}))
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

// remove accepts a file that is gone.
func (d *webdavDisk) remove(name string) error {
	response, err := d.request("DELETE", name, 15*time.Second, nil, "")
	if err == nil && response.Status == http.StatusNotFound {
		return nil
	}
	return expectSuccess(response, err)
}

func (d *webdavDisk) isFile(name string) (bool, error) {
	entry, err := d.stat(name)
	return entry != nil && !entry.directory, err
}

func (d *webdavDisk) isDirectory(name string) (bool, error) {
	entry, err := d.stat(name)
	return entry != nil && entry.directory, err
}

func (d *webdavDisk) size(name string) (int64, error) {
	entry, err := d.stat(name)
	if err == nil && (entry == nil || entry.directory || entry.size < 0) {
		err = errors.New("The file does not exist or the server does not return this value.")
	}
	if err != nil {
		return 0, err
	}
	return entry.size, nil
}

type webdavEntry struct {
	directory bool
	size      int64 // -1 when the server does not return it.
}

// stat returns nil when the entry does not exist.
func (d *webdavDisk) stat(name string) (*webdavEntry, error) {
	response, err := d.request("PROPFIND", name, 15*time.Second, map[string]string{"Depth": "0", "Content-Type": "application/xml; charset=utf-8"}, propfind)
	if err == nil && response.Status == http.StatusNotFound {
		return nil, nil
	}
	if err := expectSuccess(response, err); err != nil {
		return nil, err
	}
	count, err := countResponses(string(response.Body))
	if err != nil || count == 0 {
		return nil, err
	}
	return firstEntry(string(response.Body))
}

// firstEntry reads the first entry of a multistatus document. Only the properties with status 200 count.
func firstEntry(document string) (*webdavEntry, error) {
	decoder := xml.NewDecoder(strings.NewReader(document))
	decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }
	for {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name != (xml.Name{Space: "DAV:", Local: "response"}) {
			continue
		}
		var response struct {
			Propstat []struct {
				Status string `xml:"DAV: status"`
				Prop   struct {
					Type struct {
						Collection *struct{} `xml:"DAV: collection"`
					} `xml:"DAV: resourcetype"`
					Length string `xml:"DAV: getcontentlength"`
				} `xml:"DAV: prop"`
			} `xml:"DAV: propstat"`
		}
		if err := decoder.DecodeElement(&response, &start); err != nil {
			return nil, err
		}
		entry := &webdavEntry{size: -1}
		for _, p := range response.Propstat {
			if !strings.Contains(p.Status, " 200 ") {
				continue
			}
			entry.directory = entry.directory || p.Prop.Type.Collection != nil
			if n, err := strconv.ParseInt(strings.TrimSpace(p.Prop.Length), 10, 64); err == nil && entry.size < 0 {
				entry.size = n
			}
		}
		return entry, nil
	}
}

// encodePath is rawurlencode() of each name.
func encodePath(name string) string {
	return strings.NewReplacer("+", "%20", "%2F", "/").Replace(url.QueryEscape(name))
}
