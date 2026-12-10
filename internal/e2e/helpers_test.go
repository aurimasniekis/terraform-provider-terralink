package e2e

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
)

// mutableSchema hosts a schema document at a fixed URL whose content can
// change, like a branch or "latest" URL.
type mutableSchema struct {
	mu   sync.Mutex
	body []byte
	srv  *httptest.Server
	url  string
}

func newMutableSchema(t *testing.T, f *link.Frozen) *mutableSchema {
	t.Helper()
	m := &mutableSchema{body: f.Pretty()}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		_, _ = w.Write(m.body)
	}))
	m.url = m.srv.URL + "/foo.schema.json"
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mutableSchema) set(f *link.Frozen) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.body = f.Pretty()
}

func (m *mutableSchema) close() { m.srv.Close() }
