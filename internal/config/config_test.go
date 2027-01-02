package config

import (
	"path/filepath"
	"testing"
)

func TestLoad_Defaults(t *testing.T) {
	t.Setenv("HIVEMIND_DATA_DIR", "")
	t.Setenv("HIVEMIND_PORT", "")
	t.Setenv("HIVEMIND_EMBEDDING_DIM", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Port != 8420 {
		t.Errorf("Port = %d, want 8420", cfg.Port)
	}
	// The size of vectors callers supply; the local model's is embedding.Dim.
	if cfg.EmbeddingDim != 768 {
		t.Errorf("EmbeddingDim = %d, want 768", cfg.EmbeddingDim)
	}
	if cfg.DataDir == "" {
		t.Errorf("DataDir is empty, want a default path under the user's home directory")
	}
}

func TestLoad_Overrides(t *testing.T) {
	t.Setenv("HIVEMIND_DATA_DIR", "/tmp/hivemind-test")
	t.Setenv("HIVEMIND_PORT", "9000")
	t.Setenv("HIVEMIND_EMBEDDING_DIM", "1536")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.DataDir != "/tmp/hivemind-test" {
		t.Errorf("DataDir = %q, want /tmp/hivemind-test", cfg.DataDir)
	}
	if cfg.Port != 9000 {
		t.Errorf("Port = %d, want 9000", cfg.Port)
	}
	if cfg.EmbeddingDim != 1536 {
		t.Errorf("EmbeddingDim = %d, want 1536", cfg.EmbeddingDim)
	}
}

func TestConfig_RuntimeAndFilePaths(t *testing.T) {
	runtimeDir := filepath.Join(t.TempDir(), "hm")
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(runtimeDir, "hivemind.db"))
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.RuntimeDir() != runtimeDir {
		t.Errorf("RuntimeDir() = %q, want %q", cfg.RuntimeDir(), runtimeDir)
	}
	if want := filepath.Join(runtimeDir, "daemon.port"); cfg.PortFilePath() != want {
		t.Errorf("PortFilePath() = %q, want %q", cfg.PortFilePath(), want)
	}
	if want := filepath.Join(runtimeDir, "daemon.pid"); cfg.PIDFilePath() != want {
		t.Errorf("PIDFilePath() = %q, want %q", cfg.PIDFilePath(), want)
	}
}
