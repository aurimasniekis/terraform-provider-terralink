// Package conformance is a black-box test suite for TerraLink gateways.
// It speaks protocol v1 over HTTP with no knowledge of the implementation,
// so it verifies gateways written in any language.
package conformance

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// Config describes the gateway under test.
type Config struct {
	// Endpoint is the gateway base URL (what users put in the provider block).
	Endpoint string
	// Headers are sent with every request (credentials).
	Headers map[string]string
	// Document is the Link definition the gateway must serve.
	Document *schema.Parsed
	// Fixtures supply configurations for lifecycle tests. Types without a
	// fixture are only checked for routing and error handling.
	Fixtures Fixtures
	// HTTPClient defaults to a client with a 30s timeout that does not
	// follow redirects.
	HTTPClient *http.Client
	// AsyncTimeout bounds polling of asynchronous operations (default 2m).
	AsyncTimeout time.Duration
}

// Fixtures are the inputs for lifecycle checks, keyed by type id.
//
// String values may reference attributes of a created resource as
// "${<resource type>.<attribute>}", for example a data source looking up
// "${widget.id}".
type Fixtures struct {
	Resources   map[string]ResourceFixture   `json:"resources"`
	DataSources map[string]DataSourceFixture `json:"data_sources"`
}

// ResourceFixture configures one resource type.
type ResourceFixture struct {
	// Create is the configuration to create an instance with.
	Create map[string]any `json:"create"`
	// Update, if set and the type supports update, is applied in place.
	Update map[string]any `json:"update,omitempty"`
}

// DataSourceFixture configures one data source.
type DataSourceFixture struct {
	Config map[string]any `json:"config"`
}

// Result is the outcome of one check.
type Result struct {
	Name   string
	Status Status
	Detail string
	// Cleanup marks a result about removing what the suite created, as
	// opposed to a check of the gateway's behaviour.
	Cleanup bool
}

// Status of a check.
type Status string

const (
	Pass Status = "PASS"
	Fail Status = "FAIL"
	Skip Status = "SKIP"
)

// Report collects results.
type Report struct{ Results []Result }

// Failed reports whether any check failed.
func (r *Report) Failed() bool {
	return slices.ContainsFunc(r.Results, func(x Result) bool { return x.Status == Fail })
}

// CleanupFailures returns the failed cleanup results: objects the suite
// created and could not delete, which may still exist in the service.
func (r *Report) CleanupFailures() []Result {
	var out []Result
	for _, x := range r.Results {
		if x.Cleanup && x.Status == Fail {
			out = append(out, x)
		}
	}
	return out
}

// String renders the report as text. Cleanup failures are listed in their
// own section after the checks.
func (r *Report) String() string {
	var b strings.Builder
	counts := map[Status]int{}
	line := func(x Result) {
		fmt.Fprintf(&b, "%-4s %s", x.Status, x.Name)
		if x.Detail != "" {
			fmt.Fprintf(&b, ": %s", x.Detail)
		}
		b.WriteByte('\n')
	}
	for _, x := range r.Results {
		counts[x.Status]++
		if !(x.Cleanup && x.Status == Fail) {
			line(x)
		}
	}
	if cf := r.CleanupFailures(); len(cf) > 0 {
		b.WriteString("\nCleanup failures (these objects may still exist and need removing by hand):\n")
		for _, x := range cf {
			line(x)
		}
	}
	fmt.Fprintf(&b, "\n%d passed, %d failed, %d skipped\n", counts[Pass], counts[Fail], counts[Skip])
	return b.String()
}

type runner struct {
	cfg      Config
	doc      *schema.Document
	contract protocol.Contract
	base     string
	report   *Report
	created  map[string]map[string]any  // resource type -> latest state
	private  map[string]json.RawMessage // resource type -> latest private state
	extras   []extra                    // duplicates created by a failed idempotent retry
}

// extra is an instance beyond the one tracked per type, deleted at cleanup.
type extra struct {
	typeID  string
	state   map[string]any
	private json.RawMessage
}

// Run executes the suite. It returns an error only if the suite could not
// run at all; check failures are in the report.
func Run(ctx context.Context, cfg Config) (*Report, error) {
	if cfg.Document == nil {
		return nil, errors.New("conformance: a Link definition is required")
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if cfg.AsyncTimeout == 0 {
		cfg.AsyncTimeout = 2 * time.Minute
	}
	doc := cfg.Document.Document
	r := &runner{
		cfg:      cfg,
		doc:      doc,
		contract: protocol.Contract{Link: doc.Link.ID, Version: doc.Link.Version, Digest: cfg.Document.Digest},
		base:     strings.TrimRight(cfg.Endpoint, "/"),
		report:   &Report{},
		created:  map[string]map[string]any{},
		private:  map[string]json.RawMessage{},
	}
	// Deletes everything the suite created, however the run ends.
	defer r.cleanup(ctx)
	r.discovery(ctx)
	r.schemaEndpoint(ctx)
	r.handshake(ctx)
	r.errorHandling(ctx)
	for _, typeID := range sortedKeys(doc.Resources) {
		r.resource(ctx, typeID)
	}
	for _, typeID := range sortedKeys(doc.DataSources) {
		r.dataSource(ctx, typeID)
	}
	return r.report, nil
}

func (r *runner) pass(name string)              { r.add(name, Pass, "") }
func (r *runner) fail(name, f string, a ...any) { r.add(name, Fail, fmt.Sprintf(f, a...)) }
func (r *runner) skip(name, f string, a ...any) { r.add(name, Skip, fmt.Sprintf(f, a...)) }
func (r *runner) add(name string, s Status, detail string) {
	r.report.Results = append(r.report.Results, Result{Name: name, Status: s, Detail: detail})
}
func (r *runner) check(name string, err error) bool {
	if err != nil {
		r.fail(name, "%v", err)
		return false
	}
	r.pass(name)
	return true
}

type response struct {
	status int
	header http.Header
	body   []byte
}

func (r *runner) do(ctx context.Context, method, p string, body any) (*response, error) {
	var rd io.Reader
	if body != nil {
		switch b := body.(type) {
		case []byte:
			rd = bytes.NewReader(b)
		default:
			raw, err := json.Marshal(b)
			if err != nil {
				return nil, err
			}
			rd = bytes.NewReader(raw)
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, r.base+p, rd)
	if err != nil {
		return nil, err
	}
	for k, v := range r.cfg.Headers {
		req.Header.Set(k, v)
	}
	if body != nil {
		req.Header.Set("Content-Type", protocol.ContentType)
	}
	req.Header.Set(protocol.HeaderRequestID, "conformance-"+randomID())
	resp, err := r.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	return &response{status: resp.StatusCode, header: resp.Header, body: b}, nil
}

func randomID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// errorBody checks a non-2xx response carries protocol diagnostics with
// the expected code.
func errorBody(resp *response, wantStatus int, wantCode string) error {
	if resp.status != wantStatus {
		return fmt.Errorf("status %d, want %d (body %.200s)", resp.status, wantStatus, resp.body)
	}
	var er protocol.ErrorResponse
	if err := json.Unmarshal(resp.body, &er); err != nil || len(er.Diagnostics) == 0 {
		return fmt.Errorf("error body is not protocol diagnostics: %.200s", resp.body)
	}
	if wantCode != "" && er.Diagnostics[0].Code != wantCode {
		return fmt.Errorf("error code %q, want %q", er.Diagnostics[0].Code, wantCode)
	}
	return nil
}

func (r *runner) discovery(ctx context.Context) {
	const name = "discovery: GET /.well-known/terralink lists the Link and its contract"
	resp, err := r.do(ctx, http.MethodGet, protocol.WellKnownPath, nil)
	if err != nil {
		r.fail(name, "%v", err)
		return
	}
	if resp.status == http.StatusNotFound {
		r.skip(name, "not served (optional)")
		return
	}
	var d protocol.Discovery
	if resp.status != http.StatusOK || json.Unmarshal(resp.body, &d) != nil {
		r.fail(name, "status %d, body %.200s", resp.status, resp.body)
		return
	}
	l, ok := d.Links[r.contract.Link]
	switch {
	case !slices.Contains(d.Protocols, protocol.Version):
		r.fail(name, "protocols %v do not include %q", d.Protocols, protocol.Version)
	case !ok:
		r.fail(name, "link %q not listed", r.contract.Link)
	case !slices.ContainsFunc(l.Contracts, func(c protocol.DiscoveryVersion) bool { return c.Digest == r.contract.Digest }):
		r.fail(name, "contract %s not listed (have %v)", r.contract.Digest, l.Contracts)
	default:
		r.pass(name)
	}
}

func (r *runner) linkPath() string { return protocol.BasePath + "/links/" + r.contract.Link }

func (r *runner) schemaEndpoint(ctx context.Context) {
	const name = "schema: GET .../schema returns the expected contract"
	resp, err := r.do(ctx, http.MethodGet, r.linkPath()+"/schema", nil)
	if err != nil {
		r.fail(name, "%v", err)
		return
	}
	if resp.status == http.StatusNotFound {
		r.skip(name, "not served (optional)")
		return
	}
	if resp.status != http.StatusOK {
		r.fail(name, "status %d", resp.status)
		return
	}
	p, err := schema.Parse(resp.body)
	switch {
	case err != nil:
		r.fail(name, "served document is invalid: %v", err)
	case p.Digest != r.contract.Digest:
		r.skip(name, "serves %s %s, not the contract under test (fine for multi-version gateways)", p.Document.Link.Version, p.Digest)
	default:
		r.pass(name)
	}
}

func (r *runner) handshake(ctx context.Context) {
	resp, err := r.do(ctx, http.MethodPost, r.linkPath()+"/handshake", protocol.HandshakeRequest{Protocol: protocol.Version, Contract: r.contract})
	if err == nil && resp.status != http.StatusOK {
		err = fmt.Errorf("status %d: %.300s", resp.status, resp.body)
	}
	if err == nil {
		var hr protocol.HandshakeResponse
		if jerr := json.Unmarshal(resp.body, &hr); jerr != nil || hr.Contract.Digest != r.contract.Digest {
			err = fmt.Errorf("unexpected handshake response %.200s", resp.body)
		}
	}
	r.check("handshake: accepts the contract under test", err)

	bad := r.contract
	bad.Digest = "sha256:" + strings.Repeat("0", 64)
	resp, err = r.do(ctx, http.MethodPost, r.linkPath()+"/handshake", protocol.HandshakeRequest{Protocol: protocol.Version, Contract: bad})
	if err == nil {
		err = errorBody(resp, http.StatusConflict, protocol.CodeIncompatibleContract)
	}
	r.check("handshake: rejects an unknown contract with 409 incompatible_contract", err)
}

func (r *runner) errorHandling(ctx context.Context) {
	resp, err := r.do(ctx, http.MethodPost, protocol.BasePath+"/links/terralinkconformancenope/handshake", protocol.HandshakeRequest{Protocol: protocol.Version, Contract: r.contract})
	if err == nil {
		err = errorBody(resp, http.StatusNotFound, "")
	}
	r.check("errors: unknown Link is 404 with diagnostics", err)

	resp, err = r.do(ctx, http.MethodPost, r.linkPath()+"/handshake", []byte(`{"protocol":`))
	if err == nil {
		err = errorBody(resp, http.StatusBadRequest, protocol.CodeInvalidArgument)
	}
	r.check("errors: malformed JSON is 400 invalid_argument", err)

	resp, err = r.do(ctx, http.MethodPost, r.linkPath()+"/handshake", map[string]any{"protocol": protocol.Version, "contract": r.contract, "surprise": true})
	if err == nil {
		err = errorBody(resp, http.StatusBadRequest, protocol.CodeInvalidArgument)
	}
	r.check("errors: unknown request fields are rejected with 400", err)
}

// plan mirrors the provider: configured values, then defaults; computed
// attributes without a value are unknown (stable ones keep their prior
// value, and on update so do keep_prior ones whose unless_changed
// attributes are unchanged). Nested attributes are planned recursively.
func plan(def *schema.Resource, config map[string]any, prior map[string]any) (map[string]any, []string) {
	var unknown []string
	planned := planAttrs(def.Attributes, config, prior, "", &unknown)
	if prior != nil {
		unknown = keepPrior(def, config, planned, prior, unknown)
	}
	return planned, unknown
}

// keepPrior applies keep_prior to an update plan, as the provider does
// (ADR 0012): in dependency order, an unconfigured, unknown keep_prior
// attribute takes its prior value while every unless_changed attribute is
// known and equal to its prior value. The update check then fails a
// gateway that changes it.
func keepPrior(def *schema.Resource, config, planned, prior map[string]any, unknown []string) []string {
	isUnknown := func(name string) bool { return slices.Contains(unknown, "/"+name) }
outer:
	for _, name := range schema.KeepPriorOrder(def.Attributes) {
		if v, set := config[name]; (set && v != nil) || !isUnknown(name) {
			continue
		}
		for _, dep := range def.Attributes[name].KeepPrior.UnlessChanged {
			if isUnknown(dep) || !sameJSON(planned[dep], prior[dep]) {
				continue outer
			}
		}
		planned[name] = prior[name]
		unknown = slices.DeleteFunc(unknown, func(p string) bool { return p == "/"+name })
	}
	return unknown
}

// sameJSON compares values by their canonical JSON form, so numbers decoded
// from JSON compare equal to Go integers in fixtures.
func sameJSON(a, b any) bool {
	ra, err1 := json.Marshal(a)
	rb, err2 := json.Marshal(b)
	if err1 != nil || err2 != nil {
		return false
	}
	ca, _, err1 := schema.CanonicalJSON(ra)
	cb, _, err2 := schema.CanonicalJSON(rb)
	return err1 == nil && err2 == nil && bytes.Equal(ca, cb)
}

func planAttrs(attrs map[string]*schema.Attribute, config, prior map[string]any, at string, unknown *[]string) map[string]any {
	planned := map[string]any{}
	for _, name := range sortedKeys(attrs) {
		a := attrs[name]
		p := at + "/" + name
		v, set := config[name]
		switch {
		case a.WriteOnly:
			// Configuration only: Terraform plans and stores null.
			planned[name] = nil
		case set && v != nil:
			planned[name] = planNested(a, v, p, unknown)
		case a.Default != nil:
			d := a.Default
			if s, ok := d.(string); ok && a.Type == schema.TypeNumber {
				d = json.Number(s)
			}
			planned[name] = d
		case a.Computed && prior != nil && a.Stable:
			planned[name] = prior[name]
		case a.Computed:
			*unknown = append(*unknown, p)
			planned[name] = nil
		default:
			planned[name] = nil
		}
	}
	return planned
}

func planNested(a *schema.Attribute, v any, at string, unknown *[]string) any {
	if a.Type != schema.TypeNested {
		return v
	}
	obj := func(x any, p string) any {
		m, ok := x.(map[string]any)
		if !ok {
			return x
		}
		return planAttrs(a.Attributes, m, nil, p, unknown)
	}
	switch a.Nesting {
	case schema.NestingSingle:
		return obj(v, at)
	case schema.NestingList, schema.NestingSet:
		items, ok := v.([]any)
		if !ok {
			return v
		}
		out := make([]any, len(items))
		for i, it := range items {
			out[i] = obj(it, fmt.Sprintf("%s/%d", at, i))
		}
		return out
	case schema.NestingMap:
		m, ok := v.(map[string]any)
		if !ok {
			return v
		}
		out := map[string]any{}
		for k, it := range m {
			out[k] = obj(it, at+"/"+strings.NewReplacer("~", "~0", "/", "~1").Replace(k))
		}
		return out
	}
	return v
}

var ref = regexp.MustCompile(`^\$\{([a-z0-9_]+)\.([a-z0-9_]+)\}$`)

func (r *runner) resolve(m map[string]any) (map[string]any, error) {
	out := maps.Clone(m)
	for k, v := range out {
		s, ok := v.(string)
		if !ok {
			continue
		}
		if mm := ref.FindStringSubmatch(s); mm != nil {
			st, ok := r.created[mm[1]]
			if !ok {
				return nil, fmt.Errorf("%s references %s, which was not created", k, mm[1])
			}
			out[k] = st[mm[2]]
		}
	}
	return out, nil
}

func (r *runner) resourceCall(ctx context.Context, typeID, op string, rr protocol.ResourceRequest) (*protocol.ResourceResponse, *response, error) {
	rr.Protocol, rr.Contract = protocol.Version, r.contract
	if rr.RequestID == "" {
		rr.RequestID = "conformance-" + randomID()
	}
	resp, err := r.do(ctx, http.MethodPost, r.linkPath()+"/resources/"+typeID+"/"+op, rr)
	if err != nil {
		return nil, nil, err
	}
	if resp.status != http.StatusOK && resp.status != http.StatusAccepted {
		return nil, resp, fmt.Errorf("%s: status %d: %.300s", op, resp.status, resp.body)
	}
	var out protocol.ResourceResponse
	if err := json.Unmarshal(resp.body, &out); err != nil {
		return nil, resp, fmt.Errorf("%s: malformed response: %v", op, err)
	}
	if (resp.status == http.StatusAccepted) != (out.Operation != nil) {
		return nil, resp, fmt.Errorf("%s: status %d inconsistent with operation %v", op, resp.status, out.Operation)
	}
	return &out, resp, nil
}

// settle polls an asynchronous operation to completion.
func (r *runner) settle(ctx context.Context, typeID, op string, base protocol.ResourceRequest, out *protocol.ResourceResponse) (*protocol.ResourceResponse, error) {
	deadline := time.Now().Add(r.cfg.AsyncTimeout)
	for out.Operation != nil {
		if !r.doc.Resources[typeID].Lifecycle.Async {
			return nil, fmt.Errorf("%s returned an operation but the type does not declare lifecycle.async", op)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%s operation %s did not finish within %s", op, out.Operation.ID, r.cfg.AsyncTimeout)
		}
		time.Sleep(time.Duration(max(out.Operation.PollAfter, 1)) * time.Second / 4)
		poll := base
		poll.IdempotencyKey = ""
		poll.Operation, poll.OperationID = op, out.Operation.ID
		next, _, err := r.resourceCall(ctx, typeID, protocol.OpPoll, poll)
		if err != nil {
			return nil, err
		}
		out = next
	}
	return out, nil
}

func decodeMap(raw json.RawMessage) map[string]any {
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	_ = d.Decode(&m)
	return m
}

func (r *runner) resource(ctx context.Context, typeID string) {
	def := r.doc.Resources[typeID]
	prefix := "resource " + typeID + ": "
	fx, ok := r.cfg.Fixtures.Resources[typeID]
	if !ok || def.Removed != nil {
		r.skip(prefix+"lifecycle", "no fixture")
		return
	}
	// Wrong contract on a resource operation.
	bad := protocol.ResourceRequest{Protocol: protocol.Version, Contract: protocol.Contract{Link: r.contract.Link, Version: r.contract.Version, Digest: "sha256:" + strings.Repeat("1", 64)}, Prior: json.RawMessage(`{}`)}
	resp, err := r.do(ctx, http.MethodPost, r.linkPath()+"/resources/"+typeID+"/read", bad)
	if err == nil {
		err = errorBody(resp, http.StatusConflict, protocol.CodeIncompatibleContract)
	}
	r.check(prefix+"rejects requests under an unknown contract", err)

	cfgMap, err := r.resolve(fx.Create)
	if err != nil {
		r.fail(prefix+"create", "%v", err)
		return
	}
	planned, unknown := plan(def, cfgMap, nil)
	cfgRaw, _ := json.Marshal(cfgMap)
	plannedRaw, _ := json.Marshal(planned)
	create := protocol.ResourceRequest{Config: cfgRaw, Planned: plannedRaw, UnknownPaths: unknown}
	if def.Lifecycle.IdempotentCreate {
		create.IdempotencyKey = "conformance-" + randomID()
	}
	out, _, err := r.resourceCall(ctx, typeID, protocol.OpCreate, create)
	if err == nil {
		out, err = r.settle(ctx, typeID, protocol.OpCreate, create, out)
	}
	if err != nil {
		r.fail(prefix+"create", "%v", err)
		return
	}
	// Record the instance before checking it, so a response that fails the
	// contract check is still deleted at the end of the run.
	if raw := decodeMap(out.State); hasIdentity(def, raw) {
		blankWriteOnly(def, raw) // a gateway that echoes a secret must not leave it in the runner
		r.created[typeID] = raw
		r.private[typeID] = out.Private
	} else {
		r.report.Results = append(r.report.Results, Result{
			Name: prefix + "cleanup", Status: Fail, Cleanup: true,
			Detail: fmt.Sprintf("cannot clean up: the create response has no identity (%s), so the created object may still exist", strings.Join(def.Identity.Attributes, ", ")),
		})
	}
	state, ok := r.validState(prefix+"create returns a conforming state that keeps planned values", def, out.State, plannedRaw, unknown)
	if !ok {
		return
	}
	r.created[typeID] = decodeMap(state)
	private := out.Private

	if def.Lifecycle.IdempotentCreate {
		again, _, err := r.resourceCall(ctx, typeID, protocol.OpCreate, create)
		if err == nil {
			again, err = r.settle(ctx, typeID, protocol.OpCreate, create, again)
		}
		if err == nil {
			// The write-only check runs on every retry response, including one
			// that created a duplicate, so a leaked value is reported first.
			id := identity(def, decodeMap(again.State))
			want := identity(def, r.created[typeID])
			if id != want {
				// The duplicate is a real object: have cleanup delete it too.
				if dup := decodeMap(again.State); hasIdentity(def, dup) {
					blankWriteOnly(def, dup)
					r.extras = append(r.extras, extra{typeID: typeID, state: dup, private: again.Private})
				}
			}
			if err = checkWriteOnlyNull(def, again.State); err == nil && id != want {
				err = fmt.Errorf("retry with the same Idempotency-Key created another instance (%s, first %s)", id, want)
			}
		}
		r.check(prefix+"a create retried with the same Idempotency-Key returns the same instance", err)
	}

	if len(def.Lifecycle.NaturalKey) > 0 {
		lookup := protocol.ResourceRequest{Config: cfgRaw, Planned: plannedRaw, UnknownPaths: unknown}
		found, _, err := r.resourceCall(ctx, typeID, protocol.OpLookup, lookup)
		if err == nil {
			err = checkWriteOnlyNull(def, found.State)
		}
		if err == nil {
			if id, want := identity(def, decodeMap(found.State)), identity(def, r.created[typeID]); id != want {
				err = fmt.Errorf("lookup by natural key %v returned %s, want %s", def.Lifecycle.NaturalKey, id, want)
			}
		}
		r.check(prefix+"lookup by natural key finds the created instance", err)
	}

	read := protocol.ResourceRequest{Prior: state, Private: private}
	got, _, err := r.resourceCall(ctx, typeID, protocol.OpRead, read)
	if err == nil {
		_, err = checkState(def, got.State)
	}
	if err == nil {
		err = sameStable(def, state, got.State)
	}
	r.check(prefix+"read returns the created instance", err)
	if got != nil && len(got.Private) > 0 {
		private = got.Private
		r.private[typeID] = private
	}

	if fx.Update != nil && def.Lifecycle.Update {
		upCfg, err := r.resolve(fx.Update)
		if err != nil {
			r.fail(prefix+"update", "%v", err)
		} else {
			uPlanned, uUnknown := plan(def, upCfg, r.created[typeID])
			upCfgRaw, _ := json.Marshal(upCfg)
			uPlannedRaw, _ := json.Marshal(uPlanned)
			ur := protocol.ResourceRequest{Config: upCfgRaw, Planned: uPlannedRaw, UnknownPaths: uUnknown, Prior: state, Private: private}
			out, _, err := r.resourceCall(ctx, typeID, protocol.OpUpdate, ur)
			if err == nil {
				out, err = r.settle(ctx, typeID, protocol.OpUpdate, ur, out)
			}
			if err != nil {
				r.fail(prefix+"update", "%v", err)
			} else if st, ok := r.validState(prefix+"update returns a conforming state that keeps planned values", def, out.State, uPlannedRaw, uUnknown); ok {
				state = st
				r.created[typeID] = decodeMap(st)
				if len(out.Private) > 0 {
					private = out.Private
					r.private[typeID] = private
				}
			}
		}
	} else {
		r.skip(prefix+"update", "no update fixture or type does not support update")
	}

	// Import by identity (Terraform 1.12+) reads with a prior state that
	// holds only the identity attributes.
	idOnly := map[string]any{}
	for name := range def.Attributes {
		idOnly[name] = nil
	}
	for _, name := range def.Identity.Attributes {
		idOnly[name] = r.created[typeID][name]
	}
	idRaw, _ := json.Marshal(idOnly)
	byID, _, err := r.resourceCall(ctx, typeID, protocol.OpRead, protocol.ResourceRequest{Prior: idRaw})
	if err == nil {
		_, err = checkState(def, byID.State)
	}
	if err == nil {
		err = sameStable(def, state, byID.State)
	}
	r.check(prefix+"read locates the instance from its identity attributes alone", err)

	if def.Lifecycle.Import && len(def.Identity.Attributes) > 0 {
		id := fmt.Sprint(r.created[typeID][def.Identity.Attributes[0]])
		imp, _, err := r.resourceCall(ctx, typeID, protocol.OpImport, protocol.ResourceRequest{ImportID: id})
		if err == nil {
			_, err = checkState(def, imp.State)
		}
		if err == nil {
			err = sameStable(def, state, imp.State)
		}
		r.check(prefix+"import by identity returns the instance", err)
	}
}

// hasIdentity reports whether st has a value for every identity attribute.
func hasIdentity(def *schema.Resource, st map[string]any) bool {
	if len(def.Identity.Attributes) == 0 {
		return st != nil
	}
	for _, a := range def.Identity.Attributes {
		if st[a] == nil {
			return false
		}
	}
	return true
}

func identity(def *schema.Resource, st map[string]any) string {
	var parts []string
	for _, a := range def.Identity.Attributes {
		parts = append(parts, fmt.Sprint(st[a]))
	}
	return strings.Join(parts, "/")
}

// checkState checks a state returned by the gateway: write-only attributes
// must be null, then the state must conform to the schema. The write-only
// check runs on the raw bytes because link.CheckResourceState blanks those
// attributes. Values are never printed.
func checkState(def *schema.Resource, raw json.RawMessage) (json.RawMessage, error) {
	if err := checkWriteOnlyNull(def, raw); err != nil {
		return nil, err
	}
	return link.CheckResourceState(def, raw)
}

// blankWriteOnly sets the write-only attributes of st to nil, so a value a
// gateway wrongly returned is not kept or sent back by the suite.
func blankWriteOnly(def *schema.Resource, st map[string]any) {
	for name, a := range def.Attributes {
		if a.WriteOnly {
			if _, ok := st[name]; ok {
				st[name] = nil
			}
		}
	}
}

func checkWriteOnlyNull(def *schema.Resource, raw json.RawMessage) error {
	m := decodeMap(raw)
	var leaked []string
	for _, name := range sortedKeys(def.Attributes) {
		if def.Attributes[name].WriteOnly && m[name] != nil {
			leaked = append(leaked, strconv.Quote(name))
		}
	}
	if len(leaked) == 0 {
		return nil
	}
	return fmt.Errorf("write-only attribute(s) %s must be null in responses, but the gateway returned a value (not shown)", strings.Join(leaked, ", "))
}

func (r *runner) validState(name string, def *schema.Resource, raw, planned json.RawMessage, unknown []string) (json.RawMessage, bool) {
	full, err := checkState(def, raw)
	if err == nil {
		err = link.CheckPlannedPreserved(def.Attributes, planned, unknown, full)
	}
	if err != nil {
		r.fail(name, "%v", err)
		return nil, false
	}
	r.pass(name)
	return full, true
}

// sameStable checks that identity and stable attributes did not change.
func sameStable(def *schema.Resource, a, b json.RawMessage) error {
	ma, mb := decodeMap(a), decodeMap(b)
	for _, name := range sortedKeys(def.Attributes) {
		attr := def.Attributes[name]
		if !(attr.Stable || slices.Contains(def.Identity.Attributes, name)) {
			continue
		}
		ja, _ := json.Marshal(ma[name])
		jb, _ := json.Marshal(mb[name])
		if !bytes.Equal(ja, jb) {
			return fmt.Errorf("attribute %q changed from %s to %s", name, ja, jb)
		}
	}
	return nil
}

func (r *runner) dataSource(ctx context.Context, typeID string) {
	def := r.doc.DataSources[typeID]
	name := "data source " + typeID + ": read returns a conforming state that keeps configured values"
	fx, ok := r.cfg.Fixtures.DataSources[typeID]
	if !ok {
		r.skip(name, "no fixture")
		return
	}
	cfg, err := r.resolve(fx.Config)
	if err != nil {
		r.fail(name, "%v", err)
		return
	}
	cfgRaw, _ := json.Marshal(fullConfig(def.Attributes, cfg))
	resp, err := r.do(ctx, http.MethodPost, r.linkPath()+"/data-sources/"+typeID+"/read",
		protocol.DataSourceRequest{Protocol: protocol.Version, Contract: r.contract, RequestID: "conformance-" + randomID(), Config: cfgRaw})
	if err != nil {
		r.fail(name, "%v", err)
		return
	}
	if resp.status != http.StatusOK {
		r.fail(name, "status %d: %.300s", resp.status, resp.body)
		return
	}
	var out protocol.DataSourceResponse
	if err := json.Unmarshal(resp.body, &out); err != nil {
		r.fail(name, "malformed response: %v", err)
		return
	}
	full, err := link.CheckDataSourceState(def, out.State)
	if err == nil {
		got := decodeMap(full)
		for k, v := range cfg {
			ja, _ := json.Marshal(v)
			jb, _ := json.Marshal(got[k])
			if !bytes.Equal(ja, jb) {
				err = fmt.Errorf("configured %q = %s returned as %s", k, ja, jb)
				break
			}
		}
	}
	r.check(name, err)
}

func fullConfig(attrs map[string]*schema.Attribute, cfg map[string]any) map[string]any {
	out := map[string]any{}
	for name := range attrs {
		out[name] = cfg[name]
	}
	return out
}

// cleanupTimeout bounds the deletes that run after the checks.
func (r *runner) cleanupTimeout() time.Duration {
	return 2*r.cfg.AsyncTimeout + 30*time.Second
}

// cleanup deletes created instances in reverse order and checks delete
// semantics. It runs even when the run's context is cancelled, and a delete
// that fails is reported as a cleanup failure.
func (r *runner) cleanup(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.cleanupTimeout())
	defer cancel()
	for i := len(r.extras) - 1; i >= 0; i-- {
		x := r.extras[i]
		state, _ := json.Marshal(x.state)
		del := protocol.ResourceRequest{Prior: state, Private: x.private}
		out, _, err := r.resourceCall(ctx, x.typeID, protocol.OpDelete, del)
		if err == nil {
			_, err = r.settle(ctx, x.typeID, protocol.OpDelete, del, out)
		}
		if err != nil {
			r.report.Results = append(r.report.Results, Result{
				Name: "cleanup: could not delete duplicate " + x.typeID + " " + identity(r.doc.Resources[x.typeID], x.state), Status: Fail, Detail: err.Error(), Cleanup: true,
			})
		}
	}
	types := sortedKeys(r.created)
	sort.Sort(sort.Reverse(sort.StringSlice(types)))
	for _, typeID := range types {
		def := r.doc.Resources[typeID]
		prefix := "resource " + typeID + ": "
		state, _ := json.Marshal(r.created[typeID])
		del := protocol.ResourceRequest{Prior: state, Private: r.private[typeID]}
		out, _, err := r.resourceCall(ctx, typeID, protocol.OpDelete, del)
		if err == nil {
			_, err = r.settle(ctx, typeID, protocol.OpDelete, del, out)
		}
		if err != nil {
			r.report.Results = append(r.report.Results, Result{
				Name: "cleanup: could not delete " + typeID + " " + identity(def, r.created[typeID]), Status: Fail, Detail: err.Error(), Cleanup: true,
			})
			continue
		}
		r.pass(prefix + "delete succeeds")
		if def.Lifecycle.DetachOnDelete {
			r.skip(prefix+"read after delete is 404 not_found", "lifecycle.detach_on_delete: %s left in place by design", identity(def, r.created[typeID]))
		} else {
			_, resp, err := r.resourceCall(ctx, typeID, protocol.OpRead, protocol.ResourceRequest{Prior: state})
			if err != nil && resp != nil {
				err = errorBody(resp, http.StatusNotFound, protocol.CodeNotFound)
			} else if err == nil {
				err = errors.New("read after delete still returns the instance")
			}
			r.check(prefix+"read after delete is 404 not_found", err)
		}

		out, resp, err := r.resourceCall(ctx, typeID, protocol.OpDelete, del)
		if err != nil && resp != nil && resp.status == http.StatusNotFound {
			err = nil
		} else if err == nil {
			_, err = r.settle(ctx, typeID, protocol.OpDelete, del, out)
		}
		r.check(prefix+"deleting a deleted instance succeeds or is not_found", err)
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
