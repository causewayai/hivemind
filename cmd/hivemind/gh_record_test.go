package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/causewayai/hivemind/internal/cilog"
	"github.com/causewayai/hivemind/internal/embedding"
	"github.com/causewayai/hivemind/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRecordRun_WritesSummaryAndFailures(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(dir, "hivemind.db"))

	s, err := store.Open(filepath.Join(dir, "hivemind.db"), 768)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return testMCPServer(s, embedding.NewHashProvider(768))
	}, &mcp.StreamableHTTPOptions{Stateless: true}))
	defer ts.Close()
	port := ts.Listener.Addr().(*net.TCPAddr).Port
	if err := os.WriteFile(filepath.Join(dir, "daemon.port"), []byte(strconv.Itoa(port)), 0o644); err != nil {
		t.Fatal(err)
	}

	logText := "build\t2026-09-06T00:00:02Z ##[error]boom\n"
	metaJSON := `{"workflowName":"CI","conclusion":"failure","headSha":"abc","headBranch":"main","event":"push","jobs":[{"databaseId":7,"name":"build","conclusion":"failure"}]}`

	sess, err := dialDaemon(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	gh := func(context.Context, ...string) ([]byte, error) { return []byte(metaJSON), nil }
	if err := recordRun(context.Background(), gh, sess, "causewayai/hivemind", "42",
		[]byte(logText), filepath.Join(dir, "stdout.log")); err != nil {
		t.Fatal(err)
	}

	logTag := cilog.LogPathTag(filepath.Join(dir, "stdout.log"))
	for name, id := range map[string]string{
		"run-summary": cilog.RunExternalID("causewayai/hivemind", "42"),
		"job-failure": cilog.JobExternalID("causewayai/hivemind", "42", "7"),
	} {
		m, err := s.GetMemoryByExternalID(cilog.Source, id, "user")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if m == nil {
			t.Fatalf("%s entry not written", name)
		}
		if !slices.Contains(m.Tags, logTag) {
			t.Errorf("%s tags %q lack %q", name, m.Tags, logTag)
		}
	}
}
