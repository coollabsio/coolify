package outbound

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"hash/crc32"
	"slices"
	"strings"
)

const s3Namespace = `<?xml version="1.0" encoding="UTF-8"?>` + "\n<%s xmlns=\"http://s3.amazonaws.com/doc/2006-03-01/\">"

// InternalEndpoint tells whether only Coolify reaches the storage, because its endpoint is a Docker host name.
func (s Storage) InternalEndpoint() bool { return s.trustedHosts() != nil }

// BucketRules is a set of rules of a bucket. Rules of others stay as the provider sent them.
type BucketRules struct {
	read, write, query, missing, root, element string
	order                                      []string
}

var (
	// LifecycleRules delete objects after a time.
	LifecycleRules = BucketRules{"GetBucketLifecycleConfiguration", "PutBucketLifecycleConfiguration", "lifecycle", "NoSuchLifecycleConfiguration", "LifecycleConfiguration", "Rule",
		[]string{"Expiration", "ID", "Prefix", "Filter", "Status", "Transition", "NoncurrentVersionTransition", "NoncurrentVersionExpiration", "AbortIncompleteMultipartUpload"}}
	// CORSRules allow requests of browsers.
	CORSRules = BucketRules{"GetBucketCors", "PutBucketCors", "cors", "NoSuchCORSConfiguration", "CORSConfiguration", "CORSRule",
		[]string{"ID", "AllowedHeader", "AllowedMethod", "AllowedOrigin", "ExposeHeader", "MaxAgeSeconds"}}
)

// BucketRule is one rule of a bucket.
type BucketRule struct {
	ID             string   `xml:"ID"`
	AllowedOrigins []string `xml:"AllowedOrigin"`
	AllowedMethods []string `xml:"AllowedMethod"`
	AllowedHeaders []string `xml:"AllowedHeader"`
	Inner          string   `xml:",innerxml"`
}

// sorted gives the elements of a rule the order in which the AWS SDK returns them.
func (k BucketRules) sorted(inner string) string {
	var fields struct {
		List []struct {
			XMLName xml.Name
			Inner   string `xml:",innerxml"`
		} `xml:",any"`
	}
	if xml.Unmarshal([]byte("<rule>"+inner+"</rule>"), &fields) != nil {
		return inner
	}
	out := ""
	for _, name := range k.order {
		for _, field := range fields.List {
			if field.XMLName.Local == name {
				out += "<" + name + ">" + field.Inner + "</" + name + ">"
			}
		}
	}
	return out
}

// SetBucketRule replaces the rules for which own is true by one rule. inner is its XML.
func (c *Client) SetBucketRule(ctx context.Context, s Storage, kind BucketRules, own func(BucketRule) bool, inner string) error {
	var current struct {
		Rules     []BucketRule `xml:"Rule"`
		CORSRules []BucketRule `xml:"CORSRule"`
	}
	response, err := c.S3(ctx, s, kind.read, "", []Pair{{kind.query, ""}}, nil)
	var refused *S3Error
	switch {
	case errors.As(err, &refused) && refused.Code == kind.missing:
	case err != nil:
		return err
	default:
		if err := xml.Unmarshal(response.Body, &current); err != nil {
			return errors.New("the storage did not return the rules of the bucket")
		}
	}
	rules := slices.DeleteFunc(append(current.Rules, current.CORSRules...), own)
	for i := range rules {
		rules[i].Inner = kind.sorted(rules[i].Inner)
	}
	body := strings.Replace(s3Namespace, "%s", kind.root, 1)
	for _, rule := range append(rules, BucketRule{Inner: inner}) {
		body += "<" + kind.element + ">" + rule.Inner + "</" + kind.element + ">"
	}
	body += "</" + kind.root + ">\n"
	sum := binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE([]byte(body)))
	_, err = c.S3WithHeader(ctx, s, kind.write, "", []Pair{{kind.query, ""}}, []byte(body), map[string]string{
		"Content-Type": "application/xml", "X-Amz-Checksum-Crc32": base64.StdEncoding.EncodeToString(sum),
	})
	return err
}
