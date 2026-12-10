package examples_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/conformance"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// lockedBuffer collects a child process's stderr safely.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func python3(t *testing.T) string {
	t.Helper()
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	// Resolve the real interpreter behind shims (pyenv, asdf) so it can run
	// with an empty environment.
	out, err := exec.Command(py, "-I", "-c", "import sys; print(sys.executable); print(sys.version.split()[0])").Output()
	if err != nil {
		t.Skipf("python3 does not run: %v", err)
	}
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(string(out)), "\r\n", "\n"), "\n")
	if len(lines) != 2 || lines[0] == "" {
		t.Skipf("cannot locate the python3 interpreter: %q", out)
	}
	t.Logf("using Python %s (%s)", lines[1], lines[0])
	return lines[0]
}

// TestPythonCanonicalVectors checks the Python digest implementation
// against the shared canonical JSON test vectors.
func TestPythonCanonicalVectors(t *testing.T) {
	py := python3(t)
	cmd := exec.Command(py, "-I", "test_canonical.py", filepath.Join("..", "..", "docs", "public", "schemas", "canonical-vectors.json"))
	cmd.Dir = filepath.Join("python-link")
	cmd.Env = []string{}
	out, err := cmd.CombinedOutput()
	t.Log("\n" + string(out))
	if err != nil {
		t.Fatalf("canonical vectors failed: %v", err)
	}
}

var pythonListening = regexp.MustCompile(`on (http://\S+)`)

// TestPythonGatewayConforms runs the conformance suite against the
// standard-library Python implementation of Foo Link, with the same
// fixtures as the Go gateway.
func TestPythonGatewayConforms(t *testing.T) {
	py := python3(t)
	token := make([]byte, 16)
	_, _ = rand.Read(token)
	apiToken := hex.EncodeToString(token)

	var stderr lockedBuffer
	cmd := exec.Command(py, "-I", "gateway.py", "--addr", "127.0.0.1:0")
	cmd.Dir = filepath.Join("python-link")
	cmd.Env = []string{"FOO_API_TOKEN=" + apiToken} // nothing else from the test's environment
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("gateway stderr:\n%s", stderr.String())
		}
	})

	// The gateway binds port 0 and prints the address it got: no port race.
	ready := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if m := pythonListening.FindStringSubmatch(sc.Text()); m != nil {
				ready <- m[1]
				break
			}
		}
		_, _ = io.Copy(io.Discard, stdout) // keep draining so the child never blocks
	}()
	var endpoint string
	select {
	case endpoint = <-ready:
	case <-time.After(15 * time.Second):
		t.Fatalf("python gateway did not start; stderr:\n%s", stderr.String())
	}

	// The service's own middleware rejects calls without the token.
	resp, err := http.Post(endpoint+"/terralink/v1/links/foo/handshake", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("handshake without a token: status %d, want 401", resp.StatusCode)
	}

	raw, err := os.ReadFile(filepath.Join("foo-link", "schemas", "foo.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := schema.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	rep, err := conformance.Run(ctx, conformance.Config{
		Endpoint: endpoint,
		Headers:  map[string]string{"Authorization": "Bearer " + apiToken},
		Document: doc,
		Fixtures: fooFixtures,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + rep.String())
	if rep.Failed() {
		t.Fatal("Python gateway failed conformance")
	}
	if n := count(rep, conformance.Pass); n < 15 {
		t.Fatalf("only %d checks passed; fixtures not exercised?", n)
	}
}
