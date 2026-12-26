package ghcheck

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestNewClient_HeadersAreNeverLogged runs itself again with GODEBUG set,
// which net/http reads only as the process starts. An HTTP/2 client would then
// log every header it sends, Authorization included.
func TestNewClient_HeadersAreNeverLogged(t *testing.T) {
	if os.Getenv("GHCHECK_TEST_CHILD") == "" {
		for _, level := range []string{"1", "2"} {
			cmd := exec.Command(os.Args[0], "-test.run=^TestNewClient_HeadersAreNeverLogged$", "-test.v")
			cmd.Env = append(os.Environ(), "GHCHECK_TEST_CHILD=1", "GODEBUG=http2debug="+level)
			out, err := cmd.CombinedOutput()
			// The server logs too; only what the client sends matters, and the
			// fake token appears nowhere else.
			if err != nil {
				t.Errorf("http2debug=%s: child failed: %v", level, err)
			}
			if strings.Contains(string(out), "fake-token") {
				t.Errorf("http2debug=%s: the token was logged", level)
			}
		}
		return
	}

	log.SetOutput(os.Stderr)
	var proto string
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		proto = r.Proto
	}))
	ts.EnableHTTP2 = true // offered, and the client must not take it
	ts.StartTLS()
	defer ts.Close()

	client := NewClient()
	roots := x509.NewCertPool()
	roots.AddCert(ts.Certificate())
	client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, ts.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer fake-token-alpha")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if proto != "HTTP/1.1" {
		t.Errorf("spoke %s", proto)
	}
}

// A check is several requests at once, so that many connections are kept.
func TestNewClient_KeepsConnectionsForParallelChecks(t *testing.T) {
	tr := NewClient().Transport.(*http.Transport)
	if tr.MaxIdleConnsPerHost < maxChecks || tr.IdleConnTimeout <= 0 || tr.Proxy == nil {
		t.Errorf("MaxIdleConnsPerHost=%d IdleConnTimeout=%s", tr.MaxIdleConnsPerHost, tr.IdleConnTimeout)
	}
}
