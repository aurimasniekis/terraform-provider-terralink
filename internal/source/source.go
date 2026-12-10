// Package source retrieves Link definition documents from the sources
// declared in terralink.hcl, with bounded size, secure TLS defaults and a
// redirect policy that never forwards configured headers to another origin.
package source

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/defs"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// MaxRedirects bounds redirect chains for schema fetches.
const MaxRedirects = 5

// Fetcher retrieves definition documents.
type Fetcher interface {
	Fetch(ctx context.Context, l *defs.Link) ([]byte, error)
}

// Default is the production Fetcher.
type Default struct {
	// UserAgent is sent with HTTP requests.
	UserAgent string
	// Transport overrides the base transport (tests). It must be an
	// *http.Transport so TLS settings can be applied.
	Transport *http.Transport
}

// Fetch reads a file source or downloads a URL source.
func (d Default) Fetch(ctx context.Context, l *defs.Link) ([]byte, error) {
	switch l.Kind {
	case defs.SourceFile:
		return readFile(l.FilePath)
	case defs.SourceURL:
		return d.fetchURL(ctx, l)
	}
	return nil, fmt.Errorf("link %q: unknown source kind", l.ID)
}

func readFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	return readLimited(f)
}

func readLimited(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, schema.MaxDocumentBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > schema.MaxDocumentBytes {
		return nil, fmt.Errorf("document is larger than the %d byte limit", schema.MaxDocumentBytes)
	}
	return b, nil
}

func (d Default) client(l *defs.Link, headerNames []string) (*http.Client, error) {
	var tr *http.Transport
	if d.Transport != nil {
		tr = d.Transport.Clone()
	} else {
		tr = http.DefaultTransport.(*http.Transport).Clone()
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if tr.TLSClientConfig != nil {
		tlsCfg = tr.TLSClientConfig.Clone()
		if tlsCfg.MinVersion < tls.VersionTLS12 {
			tlsCfg.MinVersion = tls.VersionTLS12
		}
	}
	if l.CAFile != "" {
		pem, err := os.ReadFile(l.CAFile)
		if err != nil {
			return nil, fmt.Errorf("link %q: read ca_file: %w", l.ID, err)
		}
		pool := tlsCfg.RootCAs
		if pool == nil {
			if pool, err = x509.SystemCertPool(); err != nil || pool == nil {
				pool = x509.NewCertPool()
			}
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("link %q: ca_file %s contains no PEM certificates", l.ID, l.CAFile)
		}
		tlsCfg.RootCAs = pool
	}
	if l.ServerName != "" {
		tlsCfg.ServerName = l.ServerName
	}
	tr.TLSClientConfig = tlsCfg
	guard := &redirectGuard{}
	tr.DialContext = guard.dialer().DialContext
	origin := l.URL
	return &http.Client{
		Transport: tr,
		Timeout:   l.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= MaxRedirects {
				return fmt.Errorf("stopped after %d redirects", MaxRedirects)
			}
			if via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return fmt.Errorf("refusing redirect from https to %s", req.URL.Scheme)
			}
			guard.markRedirect()
			if !sameOrigin(origin, req.URL) {
				// Never forward configured credentials to another origin.
				for _, h := range headerNames {
					req.Header.Del(h)
				}
				req.Header.Del("Authorization")
				req.Header.Del("Cookie")
			}
			return nil
		},
	}, nil
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

func (d Default) fetchURL(ctx context.Context, l *defs.Link) ([]byte, error) {
	headers, err := l.Headers()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	c, err := d.client(l, names)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.URL.String(), nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept", "application/json")
	if d.UserAgent != "" {
		req.Header.Set("User-Agent", d.UserAgent)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", redactURL(l.URL), unwrapURLError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, fmt.Errorf("GET %s: unexpected status %s", redactURL(l.URL), resp.Status)
	}
	b, err := readLimited(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", redactURL(l.URL), err)
	}
	return b, nil
}

func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// redactURL removes query strings, which sometimes carry signed tokens.
func redactURL(u *url.URL) string {
	cp := *u
	if cp.RawQuery != "" {
		cp.RawQuery = "REDACTED"
	}
	cp.User = nil
	return cp.String()
}

// Describe renders a source for messages without query strings.
func Describe(l *defs.Link) string {
	if l.Kind == defs.SourceURL {
		return redactURL(l.URL)
	}
	return l.FilePath
}
