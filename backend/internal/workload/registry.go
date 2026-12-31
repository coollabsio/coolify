package workload

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/outbound"
	"app/internal/registrylogins"
)

const (
	registryTime = 20 * time.Second
	manifestType = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, " +
		"application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"
)

var (
	errImageMissing = errors.New("the registry does not have the image")
	errImagePrivate = errors.New("the registry does not give the image without a login")
)

// imageInfo is what the registry says about an image. The zero value means that nothing is known.
type imageInfo struct {
	digest        string
	architectures []string // Nil when unknown. Then every server fits.
}

type registry struct {
	http          *outbound.Client
	image         parsedImage
	host          string
	login         *registrylogins.Secret
	authorization string
}

// inspectImage asks the registry for the digest and the CPU architectures of an image. Call it without an open transaction.
// login is sent only to the registry host and to the token address of its challenge.
func inspectImage(ctx context.Context, s *apiwrite.Service, image string, login *registrylogins.Secret) (info imageInfo, err error) {
	ctx, cancel := context.WithTimeout(ctx, registryTime)
	defer cancel()
	r := &registry{http: s.HTTP, image: parseImage(image), login: login}
	if r.host = r.image.registry; r.host == "docker.io" || r.host == "index.docker.io" {
		r.host = "registry-1.docker.io"
	}
	body, err := r.get(ctx, "manifests/"+r.image.reference, manifestType)
	if err != nil {
		return info, err
	}
	sum := sha256.Sum256(body)
	info.digest = "sha256:" + hex.EncodeToString(sum[:])

	type platform struct{ OS, Architecture, Variant string }
	var manifest struct {
		Manifests []struct{ Platform platform }
		Config    struct{ Digest string }
	}
	if err := json.Unmarshal(body, &manifest); err != nil {
		return info, errors.New("the manifest of the image is not valid")
	}
	platforms := []platform{}
	for _, entry := range manifest.Manifests {
		platforms = append(platforms, entry.Platform)
	}
	if len(platforms) == 0 {
		if !digestPattern.MatchString(manifest.Config.Digest) {
			return info, errors.New("the manifest of the image has no configuration")
		}
		body, err := r.get(ctx, "blobs/"+manifest.Config.Digest, "")
		if err != nil {
			return info, err
		}
		var config platform
		if err := json.Unmarshal(body, &config); err != nil {
			return info, errors.New("the configuration of the image is not valid")
		}
		platforms = append(platforms, config)
	}
	for _, p := range platforms {
		name := normalArchitecture(p.Architecture, p.Variant)
		if name != "" && (p.OS == "" || p.OS == "linux") && !slices.Contains(info.architectures, name) {
			info.architectures = append(info.architectures, name)
		}
	}
	return info, nil
}

var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func (r *registry) get(ctx context.Context, path, accept string) ([]byte, error) {
	address := "https://" + r.host + "/v2/" + r.image.repository + "/" + path
	for redirects := 0; redirects <= 3; {
		target, err := url.Parse(address)
		if err != nil {
			return nil, err
		}
		request := r.request(address)
		if accept != "" {
			request.Header = map[string]string{"Accept": accept}
		}
		own := target.Host == r.host // The storage behind a redirect must not get the login or the token.
		if own && r.authorization != "" {
			if request.Header == nil {
				request.Header = map[string]string{}
			}
			request.Header["Authorization"] = r.authorization
		}
		response, err := r.http.Do(ctx, request)
		if err != nil {
			return nil, err
		}
		switch status := response.Status; {
		case status == http.StatusOK:
			return response.Body, nil
		case status == http.StatusUnauthorized && own && r.authorization == "":
			if err := r.authorize(ctx, response.Header.Get("WWW-Authenticate")); err != nil {
				return nil, err
			}
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			return nil, errImagePrivate
		case status == http.StatusNotFound:
			return nil, errImageMissing
		case status >= 300 && status < 400:
			next, err := target.Parse(response.Header.Get("Location"))
			if err != nil {
				return nil, errors.New("the registry sent a wrong redirect")
			}
			address = next.String()
			redirects++
		default:
			return nil, fmt.Errorf("the registry answered with status %d", status)
		}
	}
	return nil, errors.New("the registry redirects too often")
}

var challengeParameter = regexp.MustCompile(`(?i)(realm|service|scope)="([^"]*)"`)

// authorize answers a 401 challenge with Basic auth, or with a token from the realm the registry names. The realm must
// use HTTPS, and the request that asks it for a token follows no redirect.
func (r *registry) authorize(ctx context.Context, challenge string) error {
	challenge = strings.TrimSpace(challenge)
	if strings.HasPrefix(strings.ToLower(challenge), "basic") {
		if r.login == nil {
			return errImagePrivate
		}
		r.authorization = basicAuth(*r.login)
		return nil
	}
	if len(challenge) < 7 || !strings.EqualFold(challenge[:7], "Bearer ") {
		return errImagePrivate
	}
	values := map[string]string{}
	for _, match := range challengeParameter.FindAllStringSubmatch(challenge, -1) {
		values[strings.ToLower(match[1])] = match[2]
	}
	realm, err := url.Parse(values["realm"])
	if err != nil || realm.Scheme != "https" || realm.Host == "" {
		return errors.New("the registry has no usable login address")
	}
	query := realm.Query()
	scope := values["scope"]
	if scope == "" {
		scope = "repository:" + r.image.repository + ":pull"
	}
	query.Set("scope", scope)
	if values["service"] != "" {
		query.Set("service", values["service"])
	}
	realm.RawQuery = query.Encode()
	request := r.request(realm.String())
	if r.login != nil {
		request.Header = map[string]string{"Authorization": basicAuth(*r.login)}
	}
	response, err := r.http.Do(ctx, request)
	if err != nil {
		return err
	}
	switch response.Status {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return errImagePrivate
	default:
		return fmt.Errorf("the login of the registry answered with status %d", response.Status)
	}
	var answer struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if json.Unmarshal(response.Body, &answer) != nil || answer.Token == "" && answer.AccessToken == "" {
		return errors.New("the registry gave no token")
	}
	token := answer.Token
	if token == "" {
		token = answer.AccessToken
	}
	r.authorization = "Bearer " + token
	return nil
}

func basicAuth(login registrylogins.Secret) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(login.Username+":"+login.Password))
}

func (r *registry) request(address string) outbound.Request {
	// As for a Git source, a self-hosted instance can use a registry on a private network. Coolify Cloud cannot.
	rule := r.http.GitSource()
	rule.Schemes = []string{"https"}
	return outbound.Request{Method: http.MethodGet, URL: address, Rule: &rule, Redirects: outbound.NoRedirects, Timeout: 10 * time.Second, ConnectTimeout: 5 * time.Second}
}
