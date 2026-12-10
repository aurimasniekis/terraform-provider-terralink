// Package client is the provider's HTTP client for the Terralink runtime
// protocol. It never follows redirects (credentials must not leave the
// configured endpoint), bounds response sizes, and retries only operations
// that are safe to repeat.
package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/defs"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
)

// Defaults and limits.
const (
	DefaultTimeout    = 30 * time.Second
	DefaultMaxRetries = 3
	MaxResponseBytes  = 16 << 20
	baseBackoff       = 500 * time.Millisecond
	maxBackoff        = 10 * time.Second
	maxRetryAfter     = 60 * time.Second
)

// reservedHeaders cannot be overridden by provider configuration.
var reservedHeaders = map[string]bool{
	"Content-Type": true, "Accept": true, "Content-Length": true, "Host": true,
	http.CanonicalHeaderKey(protocol.HeaderRequestID):      true,
	http.CanonicalHeaderKey(protocol.HeaderIdempotencyKey): true,
	http.CanonicalHeaderKey(protocol.HeaderContract):       true,
}

// Options configure a Client.
type Options struct {
	Endpoint      string
	Headers       map[string]string
	Timeout       time.Duration
	MaxRetries    int
	CAPEM         string
	TLSServerName string
	UserAgent     string
	Contract      protocol.Contract
	// Transport overrides the base transport (tests).
	Transport *http.Transport
	// Sleep overrides time-based waiting (tests).
	Sleep func(ctx context.Context, d time.Duration) error
}

// Client talks to one Link gateway on behalf of one provider configuration.
// It is safe for concurrent use.
type Client struct {
	base       *url.URL
	headers    http.Header
	http       *http.Client
	maxRetries int
	ua         string
	contract   protocol.Contract
	sleep      func(ctx context.Context, d time.Duration) error
}

// New validates options and builds a client.
func New(o Options) (*Client, error) {
	u, err := url.Parse(strings.TrimSuffix(o.Endpoint, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("endpoint %q must be an absolute http(s) URL", o.Endpoint)
	}
	if u.Scheme == "http" && !defs.IsLoopback(u.Hostname()) {
		return nil, fmt.Errorf("endpoint %q uses plain http; only https is allowed for non-loopback hosts", o.Endpoint)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("endpoint %q must not contain credentials, a query string or a fragment; pass credentials in headers", redact(u))
	}
	h := http.Header{}
	for k, v := range o.Headers {
		ck := http.CanonicalHeaderKey(k)
		if reservedHeaders[ck] {
			return nil, fmt.Errorf("header %q is set by Terralink and cannot be overridden", k)
		}
		if strings.ContainsAny(v, "\r\n") {
			return nil, fmt.Errorf("header %q contains a line break", k)
		}
		h.Set(ck, v)
	}
	var tr *http.Transport
	if o.Transport != nil {
		tr = o.Transport.Clone()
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
	if o.CAPEM != "" {
		pool := tlsCfg.RootCAs
		if pool == nil {
			if pool, err = x509.SystemCertPool(); err != nil || pool == nil {
				pool = x509.NewCertPool()
			}
		}
		if !pool.AppendCertsFromPEM([]byte(o.CAPEM)) {
			return nil, errors.New("ca_pem contains no PEM certificates")
		}
		tlsCfg.RootCAs = pool
	}
	if o.TLSServerName != "" {
		tlsCfg.ServerName = o.TLSServerName
	}
	tr.TLSClientConfig = tlsCfg
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	retries := o.MaxRetries
	if retries < 0 {
		retries = 0
	}
	sleep := o.Sleep
	if sleep == nil {
		sleep = sleepCtx
	}
	return &Client{
		base:    u,
		headers: h,
		http: &http.Client{
			Transport: tr,
			Timeout:   timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		maxRetries: retries,
		ua:         o.UserAgent,
		contract:   o.Contract,
		sleep:      sleep,
	}, nil
}

// Contract returns the contract this client sends.
func (c *Client) Contract() protocol.Contract { return c.contract }

// Endpoint returns the endpoint without credentials.
func (c *Client) Endpoint() string { return redact(c.base) }

// Error is a failed protocol call.
type Error struct {
	// Op describes the call, e.g. "create terralink_foo_widget".
	Op string
	// Code is the protocol error code (protocol.Code*).
	Code   string
	Status int
	// Diagnostics are the gateway's structured diagnostics.
	Diagnostics []protocol.Diagnostic
	RequestID   string
	// Ambiguous is true when the request may have been processed even though
	// no response was received (timeouts, connection resets after sending).
	Ambiguous bool
	Cause     error
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString(e.Op + ": ")
	if len(e.Diagnostics) > 0 {
		b.WriteString(e.Diagnostics[0].Summary)
		if e.Diagnostics[0].Detail != "" {
			b.WriteString(": " + e.Diagnostics[0].Detail)
		}
	} else if e.Cause != nil {
		b.WriteString(e.Cause.Error())
	} else {
		b.WriteString(e.Code)
	}
	if e.RequestID != "" {
		b.WriteString(" (request ID " + e.RequestID + ")")
	}
	return b.String()
}

func (e *Error) Unwrap() error { return e.Cause }

// IsCode reports whether err is a client Error with the given code.
func IsCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

// Retry policies.
type retryPolicy int

const (
	// retrySafe: idempotent operations (reads, deletes, handshakes); retry on
	// transient errors, including ambiguous network failures.
	retrySafe retryPolicy = iota
	// retryUnsentOnly: non-idempotent writes; retry only when the request
	// provably was not processed (connection refused, or the gateway answered
	// rate_limited/unavailable, which the protocol defines as "not performed").
	retryUnsentOnly
)

// Handshake confirms that the gateway serves the provider's contract.
func (c *Client) Handshake(ctx context.Context) (*protocol.HandshakeResponse, error) {
	var out protocol.HandshakeResponse
	path := protocol.BasePath + "/links/" + url.PathEscape(c.contract.Link) + "/handshake"
	err := c.call(ctx, "handshake with "+c.contract.Link+" gateway", path, "", protocol.HandshakeRequest{Protocol: protocol.Version, Contract: c.contract}, &out, retrySafe)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Resource performs a resource operation. idempotent marks create calls that
// carry an idempotency key honored by the gateway.
func (c *Client) Resource(ctx context.Context, opName, typeID, op string, req *protocol.ResourceRequest, idempotent bool) (*protocol.ResourceResponse, error) {
	req.Protocol = protocol.Version
	req.Contract = c.contract
	if req.RequestID == "" {
		req.RequestID = NewID()
	}
	if dl, ok := ctx.Deadline(); ok {
		req.Deadline = dl.UTC().Format(time.RFC3339Nano)
	}
	policy := retrySafe
	if op == protocol.OpCreate && !idempotent {
		policy = retryUnsentOnly
	}
	var out protocol.ResourceResponse
	path := protocol.BasePath + "/links/" + url.PathEscape(c.contract.Link) + "/resources/" + url.PathEscape(typeID) + "/" + op
	if err := c.call(ctx, opName, path, req.IdempotencyKey, req, &out, policy); err != nil {
		return nil, err
	}
	return &out, nil
}

// DataSource reads a data source.
func (c *Client) DataSource(ctx context.Context, opName, typeID string, req *protocol.DataSourceRequest) (*protocol.DataSourceResponse, error) {
	req.Protocol = protocol.Version
	req.Contract = c.contract
	if req.RequestID == "" {
		req.RequestID = NewID()
	}
	if dl, ok := ctx.Deadline(); ok {
		req.Deadline = dl.UTC().Format(time.RFC3339Nano)
	}
	var out protocol.DataSourceResponse
	path := protocol.BasePath + "/links/" + url.PathEscape(c.contract.Link) + "/data-sources/" + url.PathEscape(typeID) + "/read"
	if err := c.call(ctx, opName, path, "", req, &out, retrySafe); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) call(ctx context.Context, opName, path, idemKey string, in, out any, policy retryPolicy) error {
	body, err := json.Marshal(in)
	if err != nil {
		return &Error{Op: opName, Code: protocol.CodeInternal, Cause: err}
	}
	reqID := requestIDOf(in)
	var last *Error
	for attempt := 0; ; attempt++ {
		e, retryAfter := c.once(ctx, opName, path, idemKey, reqID, body, out)
		if e == nil {
			return nil
		}
		last = e
		if attempt >= c.maxRetries || !c.retryable(e, policy) || ctx.Err() != nil {
			break
		}
		wait := backoff(attempt, retryAfter)
		if dl, ok := ctx.Deadline(); ok && time.Until(dl) < wait {
			break
		}
		if err := c.sleep(ctx, wait); err != nil {
			break
		}
	}
	return last
}

func (c *Client) retryable(e *Error, policy retryPolicy) bool {
	switch {
	case protocol.Retryable(e.Code) && e.Status != 0:
		// The gateway answered rate_limited/unavailable: not performed.
		return true
	case e.Status == 0 && !e.Ambiguous:
		// The request never reached the gateway (e.g. connection refused).
		return e.Code == protocol.CodeUnavailable
	case e.Ambiguous:
		return policy == retrySafe
	}
	return false
}

func (c *Client) once(ctx context.Context, opName, path, idemKey, reqID string, body []byte, out any) (*Error, time.Duration) {
	u := *c.base
	u.Path = strings.TrimSuffix(u.Path, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return &Error{Op: opName, Code: protocol.CodeInternal, Cause: err}, 0
	}
	for k, vs := range c.headers {
		req.Header[k] = append([]string(nil), vs...)
	}
	req.Header.Set("Content-Type", protocol.ContentType)
	req.Header.Set("Accept", protocol.ContentType)
	req.Header.Set(protocol.HeaderContract, c.contract.Digest)
	if reqID != "" {
		req.Header.Set(protocol.HeaderRequestID, reqID)
	}
	if idemKey != "" {
		req.Header.Set(protocol.HeaderIdempotencyKey, idemKey)
	}
	if c.ua != "" {
		req.Header.Set("User-Agent", c.ua)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return transportError(opName, reqID, err), 0
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if err != nil {
		return &Error{Op: opName, Code: protocol.CodeUnavailable, RequestID: reqID, Ambiguous: true, Cause: fmt.Errorf("reading response: %w", err)}, 0
	}
	if len(raw) > MaxResponseBytes {
		return &Error{Op: opName, Code: protocol.CodeInternal, Status: resp.StatusCode, RequestID: reqID, Cause: fmt.Errorf("response larger than %d bytes", MaxResponseBytes)}, 0
	}
	if rid := resp.Header.Get(protocol.HeaderRequestID); rid != "" {
		reqID = rid
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return &Error{Op: opName, Code: protocol.CodeInternal, Status: resp.StatusCode, RequestID: reqID,
			Cause: fmt.Errorf("gateway answered with redirect %s to %q; Terralink never follows redirects for runtime requests so credentials cannot leak. Set the provider endpoint to the final URL", resp.Status, resp.Header.Get("Location"))}, 0
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var er protocol.ErrorResponse
		code := protocol.CodeForStatus(resp.StatusCode)
		if json.Unmarshal(raw, &er) == nil && len(er.Diagnostics) > 0 {
			if er.Diagnostics[0].Code != "" {
				code = er.Diagnostics[0].Code
			}
		} else {
			er.Diagnostics = []protocol.Diagnostic{{Severity: protocol.SeverityError, Code: code,
				Summary: fmt.Sprintf("Gateway returned HTTP %s", resp.Status), Detail: truncate(string(raw), 512)}}
		}
		retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))
		if retryAfter == 0 && er.RetryAfter > 0 {
			retryAfter = time.Duration(er.RetryAfter) * time.Second
		}
		return &Error{Op: opName, Code: code, Status: resp.StatusCode, Diagnostics: er.Diagnostics, RequestID: reqID}, retryAfter
	}
	// An empty success body (for example 204 No Content on delete) is an
	// empty response.
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(out); err != nil {
			return &Error{Op: opName, Code: protocol.CodeInternal, Status: resp.StatusCode, RequestID: reqID, Cause: fmt.Errorf("malformed gateway response: %w", err)}, 0
		}
	}
	return nil, 0
}

func transportError(opName, reqID string, err error) *Error {
	e := &Error{Op: opName, Code: protocol.CodeUnavailable, RequestID: reqID, Cause: unwrapURL(err)}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		e.Ambiguous = true
		return e
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return e // never sent
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return e
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return e
	}
	var certErr *tls.CertificateVerificationError
	if errors.As(err, &certErr) {
		// Not transient: retrying cannot fix an untrusted certificate.
		e.Code = protocol.CodeInternal
		return e
	}
	e.Ambiguous = true
	return e
}

func unwrapURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func backoff(attempt int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		return min(retryAfter, maxRetryAfter)
	}
	d := time.Duration(float64(baseBackoff) * math.Pow(2, float64(attempt)))
	d = min(d, maxBackoff)
	// Full jitter in [d/2, d).
	return d/2 + time.Duration(mrand.Int64N(int64(d/2)+1))
}

func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if s, err := strconv.Atoi(v); err == nil && s >= 0 {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func requestIDOf(in any) string {
	switch r := in.(type) {
	case *protocol.ResourceRequest:
		return r.RequestID
	case *protocol.DataSourceRequest:
		return r.RequestID
	}
	return NewID()
}

// NewID returns a random hex identifier for requests and idempotency keys.
func NewID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func redact(u *url.URL) string {
	cp := *u
	cp.User = nil
	cp.RawQuery = ""
	return cp.String()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
