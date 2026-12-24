package webhooks

import (
	"strconv"
	"strings"
	"testing"

	"app/internal/apiwrite"
)

func TestMatchPaths(t *testing.T) {
	for _, c := range []struct {
		patterns, file string
		want           bool
	}{
		{"api/**", "api/a/b.go", true},
		{"api/**", "apis/a.go", false},
		{"*.md", "readme.md", true},
		{"*.md", "docs/readme.md", false},
		{"**/*.md", "docs/a/readme.md", true},
		{"api/**\n!api/docs/**", "api/docs/a.md", false},
		{"api/**\n!api/docs/**\napi/docs/keep.md", "api/docs/keep.md", true},
		{"!docs/**", "src/main.go", true},
		{"!docs/**", "docs/a.md", false},
		{"src/?.go", "src/a.go", true},
		{"src/?.go", "src/ab.go", false},
		{"src/[ab].go", "src/b.go", true},
		{"src/[!ab].go", "src/b.go", false},
		{"0", "0", false},
	} {
		if got := matchPaths([]string{c.file}, strings.Split(parseWatchPaths(c.patterns), "\n")); got != c.want {
			t.Errorf("%q with %q: %v", c.patterns, c.file, got)
		}
	}
	if got := parseWatchPaths(" /api/** \n\n! /docs/** "); got != "api/**\n!docs/**" {
		t.Errorf("normalized to %q", got)
	}
}

func TestRepositoryMatches(t *testing.T) {
	for stored, want := range map[string]bool{
		"acme/shop": true, "Acme/Shop.git": true, "https://git.example.com/group/acme/shop.git": true, "git@git.example.com:acme/shop.git": true,
		"ssh://git@git.example.com:7999/acme/shop.git": true, "git@git.example.com:2222/acme/shop": true, "xacme/shop": false, "https://acme/shop": false, "": false, "acme/shop/x": false,
	} {
		if got := repositoryMatches(stored, "acme/shop"); got != want {
			t.Errorf("%q: %v", stored, got)
		}
	}
	for name, want := range map[string]string{" /acme/shop.git/ ": "acme/shop", "acme/shop.git": "acme/shop", "shop": "", "acme/sh%op": "", "../shop": "../shop", "acme/shop?x": ""} {
		if got := fullName(name); got != want {
			t.Errorf("fullName(%q) = %q", name, got)
		}
	}
}

func TestVerifyStripe(t *testing.T) {
	body, secret, now := []byte(`{}`), "whsec", int64(1000000)
	header := func(at int64, key string) string {
		return "t=" + strconv.FormatInt(at, 10) + ",v1=" + sign([]byte(strconv.FormatInt(at, 10)+".{}"), key)
	}
	for _, c := range []struct {
		header string
		want   error
	}{
		{header(now, secret), nil}, {header(now-300, secret), nil}, {header(now-301, secret), errStripeSignature}, {header(now+301, secret), errStripeSignature},
		{header(now, "other"), errStripeSignature}, {"", errStripeSignature}, {"t=1000000", errStripeSignature}, {"v1", errStripePayload}, {header(now, secret) + ",v1", errStripePayload},
	} {
		if got := verifyStripe(body, c.header, secret, now); got != c.want {
			t.Errorf("%q: %v", c.header, got)
		}
	}
}

func TestPreviewTrust(t *testing.T) {
	for _, c := range []struct {
		source, target, webhook any
		public, trusted, fork   bool
	}{
		{int64(1), int64(1), int64(1), false, true, false},
		{int64(1), "1", " 1 ", false, true, false},
		{int64(2), int64(1), int64(1), false, false, true},
		{int64(2), int64(1), int64(1), true, true, true},
		{int64(2), int64(2), int64(1), true, false, false},
		{nil, int64(1), int64(1), true, false, true},
		{apiwrite.M(), int64(1), int64(1), true, false, true},
	} {
		if got := trustedPreview(c.source, c.target, c.webhook, c.public); got != c.trusted {
			t.Errorf("trusted %v: %v", c, got)
		}
		if got := isFork(c.source, c.target); got != c.fork {
			t.Errorf("fork %v: %v", c, got)
		}
	}
}
