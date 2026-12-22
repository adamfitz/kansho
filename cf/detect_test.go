package cf

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestDetectcfForDomainOnlyIgnoresMangareadTurnstileMarkup(t *testing.T) {
	for _, tt := range []struct {
		domain string
		want   bool
	}{
		{domain: "www.mangaread.org", want: false},
		{domain: "other.example", want: true},
	} {
		t.Run(tt.domain, func(t *testing.T) {
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Server": []string{"cloudflare"}},
				Body:       io.NopCloser(strings.NewReader(`<html><div class="cf-turnstile"></div></html>`)),
			}

			detected, _, err := DetectcfForDomain(resp, tt.domain)
			if err != nil {
				t.Fatalf("DetectcfForDomain returned error: %v", err)
			}
			if detected != tt.want {
				t.Fatalf("DetectcfForDomain(%q) = %v, want %v", tt.domain, detected, tt.want)
			}
		})
	}
}

func TestDetectcfRecognizesExplicitChallengeSignals(t *testing.T) {
	tests := []struct {
		name   string
		header http.Header
		body   string
	}{
		{
			name:   "Cloudflare challenge response header",
			header: http.Header{"Cf-Mitigated": []string{"challenge"}},
		},
		{
			name: "human verification page",
			body: `<html><body>Verify you are human</body></html>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     tt.header,
				Body:       io.NopCloser(strings.NewReader(tt.body)),
			}

			detected, _, err := DetectcfForDomain(resp, "www.mangaread.org")
			if err != nil {
				t.Fatalf("DetectcfForDomain returned error: %v", err)
			}
			if !detected {
				t.Fatal("expected explicit challenge signal to be detected")
			}
		})
	}
}

func TestDetectcfForDomainScopesChallengeHeaderToMangaread(t *testing.T) {
	for _, tt := range []struct {
		domain string
		want   bool
	}{
		{domain: "www.mangaread.org", want: true},
		{domain: "other.example", want: false},
	} {
		t.Run(tt.domain, func(t *testing.T) {
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Cf-Mitigated": []string{"challenge"}},
				Body:       io.NopCloser(strings.NewReader(`<html><body>Normal page</body></html>`)),
			}

			detected, _, err := DetectcfForDomain(resp, tt.domain)
			if err != nil {
				t.Fatalf("DetectcfForDomain returned error: %v", err)
			}
			if detected != tt.want {
				t.Fatalf("DetectcfForDomain(%q) = %v, want %v", tt.domain, detected, tt.want)
			}
		})
	}
}
