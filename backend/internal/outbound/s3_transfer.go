package outbound

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// StorageTarget checks the endpoint of a storage and returns the addresses that a transfer may use, IPv4 first.
func (c *Client) StorageTarget(ctx context.Context, s Storage) (host string, port int, ips []string, err error) {
	target, err := c.Resolve(ctx, Rule{TrustedHosts: s.trustedHosts()}, s.Endpoint)
	if err != nil {
		return "", 0, nil, err
	}
	if len(target.IPs) > 0 {
		for _, ip := range target.addresses() {
			ips = append(ips, ip.String())
		}
	}
	return target.Host, target.Port, ips, nil
}

var spaces = regexp.MustCompile(`\s+`)

// PresignURL returns a URL that sends one object without the keys of the storage, as S3Client::createPresignedRequest()
// does. query has more parameters that the signature covers, for example response-content-disposition.
func PresignURL(s Storage, method, key string, query []Pair, validFor time.Duration, now time.Time) (string, error) {
	return presign(s, method, key, "", query, validFor, now)
}

// PresignUpload returns a URL for one PUT. The request must send the header Content-Disposition with the same text.
func PresignUpload(s Storage, key, disposition string, validFor time.Duration, now time.Time) (string, error) {
	return presign(s, "PUT", key, disposition, nil, validFor, now)
}

func presign(s Storage, method, key, disposition string, query []Pair, validFor time.Duration, now time.Time) (string, error) {
	endpoint, err := url.Parse(s.Endpoint)
	if err != nil || endpoint.Host == "" {
		return "", errors.New("the storage endpoint is invalid")
	}
	path := strings.TrimRight(endpoint.EscapedPath(), "/")
	if s.PathStyle {
		path += "/" + escapePath(s.Bucket)
	} else {
		endpoint.Host = s.Bucket + "." + endpoint.Host
	}
	path += "/" + escapePath(strings.TrimLeft(key, "/"))
	now = now.UTC()
	scope := now.Format("20060102") + "/" + s.Region + "/s3/aws4_request"
	signed, headers := "host", ""
	if disposition != "" {
		signed, headers = "content-disposition;host", "content-disposition:"+spaces.ReplaceAllString(disposition, " ")+"\n"
	}
	query = append(query[:len(query):len(query)], Pair{"X-Amz-Content-Sha256", "UNSIGNED-PAYLOAD"}, Pair{"X-Amz-Algorithm", "AWS4-HMAC-SHA256"},
		Pair{"X-Amz-Credential", s.Key + "/" + scope}, Pair{"X-Amz-Date", now.Format("20060102T150405Z")}, Pair{"X-Amz-SignedHeaders", signed},
		Pair{"X-Amz-Expires", strconv.Itoa(int(validFor / time.Second))})
	host := endpoint.Host
	if endpoint.Port() == fmt.Sprint(defaultPorts[endpoint.Scheme]) {
		host = strings.TrimSuffix(host, ":"+endpoint.Port())
	}
	text := joinQuery(query)
	canonical := strings.Join([]string{method, path, sortedQuery(query), headers + "host:" + host, "", signed, "UNSIGNED-PAYLOAD"}, "\n")
	signature := hex.EncodeToString(hmacSHA256(signingKey(s, now), "AWS4-HMAC-SHA256\n"+now.Format("20060102T150405Z")+"\n"+scope+"\n"+hash([]byte(canonical))))
	return endpoint.Scheme + "://" + host + path + "?" + text + "&X-Amz-Signature=" + signature, nil
}
