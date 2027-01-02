package outbound

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/cryptreader"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"go.laravel.com/crypt"
)

// Storage is an s3_storages row of type s3.
type Storage struct {
	UUID, Endpoint, Region, Bucket, Key, Secret string
	PathStyle, SkipTLSVerify                    bool
	// Anonymous sends one request without a signature.
	Anonymous bool
}

// LoadStorage reads a storage by id. The caller must check that its team may use it. Only the type s3 is supported.
func LoadStorage(ctx context.Context, db *sqltext.DB, key *crypt.Encrypter, id int64) (Storage, error) {
	var s Storage
	var kind string
	var endpoint sql.NullString
	var pathStyle, skip sql.NullBool
	err := db.QueryRowContext(ctx, `SELECT uuid, type, endpoint, region, bucket, key, secret, use_path_style_endpoint, skip_tls_verification FROM s3_storages WHERE id = $1`, id).
		Scan(&s.UUID, &kind, &endpoint, &s.Region, &s.Bucket, &s.Key, &s.Secret, &pathStyle, &skip)
	if err != nil {
		return s, fmt.Errorf("load storage %d: %w", id, err)
	}
	if kind != "s3" {
		return s, errors.New("storage type " + kind + " is not supported in Go")
	}
	s.Endpoint, s.PathStyle, s.SkipTLSVerify = endpoint.String, !pathStyle.Valid || pathStyle.Bool, skip.Bool
	if s.Key, err = cryptreader.String(key, s.Key); err != nil {
		return s, errors.New("The payload is invalid.")
	}
	if s.Secret, err = cryptreader.String(key, s.Secret); err != nil {
		return s, errors.New("The payload is invalid.")
	}
	return s, nil
}

func (s Storage) trustedHosts() []string {
	if parsed, err := url.Parse(s.Endpoint); err == nil && s.UUID == "minio" && parsed.Hostname() == "coolify-minio" {
		return []string{"coolify-minio"}
	}
	return nil
}

// s3MaxBytes is the limit of an S3 answer: a listing of 1000 keys, a picture, or a part of 8 MiB of an archive.
const s3MaxBytes = 16 << 20

var bucketName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{1,61}[a-zA-Z0-9]$`)

// ValidBucketName is ValidationPatterns::isValidS3BucketName().
func ValidBucketName(name string) bool {
	ip, isIP := ParseIP(name)
	return bucketName.MatchString(name) && !strings.Contains(name, "..") && !strings.Contains(name, ".-") && !strings.Contains(name, "-.") && !(isIP && ip.Is4())
}

// S3Error is an error response of the storage. Error has no signed header and no key.
type S3Error struct {
	Operation, URL string
	Status         int
	Code, Message  string
	Body           []byte
}

func (e *S3Error) Error() string {
	text := fmt.Sprintf("Error executing \"%s\" on \"%s\"; AWS HTTP error:\n", e.Operation, e.URL)
	kind := "client"
	if e.Status >= 500 {
		kind = "server"
	}
	if e.Code == "" && len(e.Body) > 0 {
		return text + " Unable to parse error information from response - Error parsing XML: String could not be parsed as XML"
	}
	if e.Code == "" {
		return text + fmt.Sprintf(" Unable to parse error information from response - status %d", e.Status)
	}
	return text + fmt.Sprintf("%s (%s): %s", e.Code, kind, e.Message)
}

var throttled = []string{"RequestLimitExceeded", "Throttling", "ThrottlingException", "ThrottledException", "ProvisionedThroughputExceededException",
	"RequestThrottled", "BandwidthLimitExceeded", "RequestThrottledException", "TooManyRequestsException", "IDPCommunicationError", "EC2ThrottledException"}

// Pair is one query parameter.
type Pair struct{ Name, Value string }

var methods = map[string]string{"ListObjectsV2": "GET", "HeadObject": "HEAD", "HeadBucket": "HEAD", "PutObject": "PUT", "GetObject": "GET", "DeleteObject": "DELETE", "AbortMultipartUpload": "DELETE",
	"CreateMultipartUpload": "POST", "ListParts": "GET", "CompleteMultipartUpload": "POST",
	"GetBucketLifecycleConfiguration": "GET", "PutBucketLifecycleConfiguration": "PUT", "GetBucketCors": "GET", "PutBucketCors": "PUT"}

type listResult struct {
	IsTruncated           bool
	NextContinuationToken string
	Contents              []struct{ Key string }
}

// TestStorage is the S3 part of S3Storage::testConnection(): it checks the endpoint and the bucket name, then
// lists the bucket. When the provider rejects path-style URLs, it tries virtual-hosted URLs. It returns the
// addressing style to save. The caller saves is_usable and sends the mail.
func (c *Client) TestStorage(ctx context.Context, s Storage, settingsURL string) (pathStyle bool, err error) {
	pathStyle, err = c.ProbeStorage(ctx, s, settingsURL)
	return pathStyle, friendlyStorageError(err)
}

// ProbeStorage is TestStorage with the error of the storage itself, which PHP puts in the mail.
func (c *Client) ProbeStorage(ctx context.Context, s Storage, settingsURL string) (pathStyle bool, err error) {
	if phpvalue.Trim(s.Endpoint) == "" {
		return s.PathStyle, errors.New("S3 endpoint is not allowed: The endpoint field is required.")
	}
	if message := c.Validate(ctx, Rule{TrustedHosts: s.trustedHosts()}, "endpoint", s.Endpoint, settingsURL); message != "" {
		return s.PathStyle, errors.New("S3 endpoint is not allowed: " + message)
	}
	if s.Bucket == "" {
		return s.PathStyle, errors.New("S3 bucket name is not allowed: The bucket field is required.")
	}
	if !ValidBucketName(s.Bucket) {
		return s.PathStyle, errors.New("S3 bucket name is not allowed: The bucket must be a valid S3 bucket name: 3-63 letters, numbers, dots, or hyphens; start and end with a letter or number; no consecutive dots, dot-hyphen pairs, or IP address format.")
	}
	err = c.listAll(ctx, s)
	if err != nil && s.PathStyle && rejectsPathStyle(err) {
		s.PathStyle = false
		if c.listAll(ctx, s) == nil {
			return false, nil
		}
		s.PathStyle = true
	}
	if err != nil {
		err = fmt.Errorf("Unable to list contents for '', shallow listing\n\nReason: %w", err)
	}
	return s.PathStyle, err
}

func rejectsPathStyle(err error) bool {
	message := strings.ToLower(err.Error())
	return slices.ContainsFunc([]string{"secondleveldomainforbidden", "pathstyledomainforbidden", "virtual hosted style", "virtual-hosted style", "virtual-styled"},
		func(part string) bool { return strings.Contains(message, part) })
}

func friendlyStorageError(err error) error {
	if err == nil {
		return nil
	}
	message := strings.ToLower(err.Error())
	for _, part := range []string{"timed out", "timeout", "connection refused", "could not resolve", "curl error 28"} {
		if strings.Contains(message, part) {
			return errors.New("Could not connect to the S3 endpoint within 15 seconds. Please verify the endpoint, bucket, credentials, region, and network/firewall settings.")
		}
	}
	return err
}

func (c *Client) listAll(ctx context.Context, s Storage) error {
	token := ""
	for {
		query := []Pair{{"list-type", "2"}, {"prefix", ""}, {"delimiter", "/"}}
		if token != "" {
			query = append(query, Pair{"continuation-token", token})
		}
		response, err := c.S3(ctx, s, "ListObjectsV2", "", query, nil)
		if err != nil {
			return err
		}
		var list listResult
		if err := xml.Unmarshal(response.Body, &list); err != nil {
			return errors.New("the storage did not return a bucket listing")
		}
		if !list.IsTruncated || list.NextContinuationToken == "" {
			return nil
		}
		token = list.NextContinuationToken
	}
}

// S3 sends one signed request. operation is ListObjectsV2, HeadBucket, HeadObject, GetObject, PutObject or
// DeleteObject. Like the AWS SDK, it tries a connection error, a throttled request and a server error three
// times in total.
func (c *Client) S3(ctx context.Context, s Storage, operation, key string, query []Pair, body []byte) (*Response, error) {
	return c.S3WithHeader(ctx, s, operation, key, query, body, nil)
}

// S3WithHeader is S3 with more headers, such as Range. The signature does not cover them.
func (c *Client) S3WithHeader(ctx context.Context, s Storage, operation, key string, query []Pair, body []byte, more map[string]string) (*Response, error) {
	method, ok := methods[operation]
	if !ok {
		return nil, errors.New("unknown S3 operation " + operation)
	}
	endpoint, err := url.Parse(s.Endpoint)
	if err != nil || endpoint.Host == "" {
		return nil, errors.New("the storage endpoint is invalid")
	}
	rule := &Rule{TrustedHosts: s.trustedHosts()}
	path := strings.TrimRight(endpoint.EscapedPath(), "/")
	if s.PathStyle {
		path += "/" + escapePath(s.Bucket)
	} else {
		settings := c.loadSettings(ctx)
		if host := strings.ToLower(endpoint.Hostname()); settings.allowedHost(*rule, strings.TrimRight(host, ".")) {
			rule.TrustedHosts = append(rule.TrustedHosts, strings.ToLower(s.Bucket+"."+host))
		}
		endpoint.Host = s.Bucket + "." + endpoint.Host
	}
	aboutBucket := strings.Contains(operation, "BucketLifecycle") || strings.Contains(operation, "BucketCors")
	if !aboutBucket || !s.PathStyle {
		path += "/" + escapePath(key)
	}
	target := endpoint.Scheme + "://" + endpoint.Host + path
	address := target
	if len(query) > 0 {
		address += "?" + joinQuery(query)
	}
	if aboutBucket {
		address = strings.TrimSuffix(address, "=")
	}
	if operation == "CreateMultipartUpload" { // ?uploads has no value.
		address = strings.TrimSuffix(address, "=")
	}
	canonicalQuery := sortedQuery(query)
	for attempt := 0; ; attempt++ {
		header := map[string]string{}
		if !s.Anonymous {
			header = sign(s, method, endpoint, path, canonicalQuery, body, time.Now().UTC())
		}
		maps.Copy(header, more)
		response, err := c.Do(ctx, Request{Method: method, URL: address, Header: header, Body: body, Rule: rule, Redirects: NoRedirects,
			Timeout: 15 * time.Second, ConnectTimeout: 15 * time.Second, SkipTLSVerify: s.SkipTLSVerify, MaxBytes: s3MaxBytes, raw: true})
		retry := false
		if err != nil {
			_, retry = errors.AsType[*ConnectionError](err)
			err = fmt.Errorf("Error executing \"%s\" on \"%s\"; AWS HTTP error:\n%w", operation, address, err)
		} else if response.Successful() {
			return response, nil
		} else {
			failure := &S3Error{Operation: operation, URL: address, Status: response.Status, Body: response.Body}
			var parsed struct{ Code, Message string }
			if xml.Unmarshal(response.Body, &parsed) == nil {
				failure.Code, failure.Message = parsed.Code, parsed.Message
			}
			err = failure
			retry = slices.Contains([]int{500, 502, 503, 504}, response.Status) ||
				slices.Contains(throttled, parsed.Code)
		}
		if !retry || attempt == 2 || s.Anonymous {
			return nil, err
		}
		if err := c.Sleep(ctx, time.Duration(rand.IntN(min(20000, 100<<attempt)+1))*time.Millisecond); err != nil {
			return nil, err
		}
	}
}

func escapedPairs(query []Pair) []string {
	pairs := make([]string, len(query))
	for i, pair := range query {
		pairs[i] = phpvalue.RawURLEncode(pair.Name) + "=" + phpvalue.RawURLEncode(pair.Value)
	}
	return pairs
}

func joinQuery(query []Pair) string { return strings.Join(escapedPairs(query), "&") }

func sortedQuery(query []Pair) string {
	pairs := escapedPairs(query)
	slices.Sort(pairs)
	return strings.Join(pairs, "&")
}

func escapePath(path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		parts[i] = phpvalue.RawURLEncode(part)
	}
	return strings.Join(parts, "/")
}

func sign(s Storage, method string, endpoint *url.URL, path, query string, body []byte, now time.Time) map[string]string {
	stamp, day := now.Format("20060102T150405Z"), now.Format("20060102")
	payload := hash(body)
	host := endpoint.Host
	if endpoint.Port() == fmt.Sprint(defaultPorts[endpoint.Scheme]) {
		host = strings.TrimSuffix(host, ":"+endpoint.Port())
	}
	const signed = "host;x-amz-content-sha256;x-amz-date"
	canonical := strings.Join([]string{method, path, query, "host:" + host, "x-amz-content-sha256:" + payload, "x-amz-date:" + stamp, "", signed, payload}, "\n")
	scope := day + "/" + s.Region + "/s3/aws4_request"
	signature := hex.EncodeToString(hmacSHA256(signingKey(s, now), "AWS4-HMAC-SHA256\n"+stamp+"\n"+scope+"\n"+hash([]byte(canonical))))
	return map[string]string{
		"X-Amz-Content-Sha256": payload,
		"X-Amz-Date":           stamp,
		"Authorization":        "AWS4-HMAC-SHA256 Credential=" + s.Key + "/" + scope + ", SignedHeaders=" + signed + ", Signature=" + signature,
	}
}

func signingKey(s Storage, now time.Time) []byte {
	key := []byte("AWS4" + s.Secret)
	for _, part := range []string{now.Format("20060102"), s.Region, "s3", "aws4_request"} {
		key = hmacSHA256(key, part)
	}
	return key
}

func hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, text string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(text))
	return mac.Sum(nil)
}
