// Package config loads the daemon's runtime configuration from environment
// variables, applying defaults where unset.
package config

import (
	"os"
	"path/filepath"
	"strconv"
)

// Config holds the daemon's runtime settings.
type Config struct {
	DataDir string
	Port    int
	// EmbeddingDim is the size of the precomputed vectors that callers may
	// supply. It does not set the local model's, which is embedding.Dim.
	EmbeddingDim int
}

// RuntimeDir is the directory holding the daemon's runtime files (port file,
// pid file, lock file, logs, models) — the parent of the database file.
func (c *Config) RuntimeDir() string { return filepath.Dir(c.DataDir) }

// PortFilePath is where the daemon records the TCP port it bound.
func (c *Config) PortFilePath() string { return filepath.Join(c.RuntimeDir(), "daemon.port") }

// PIDFilePath is where the daemon records its process ID.
func (c *Config) PIDFilePath() string { return filepath.Join(c.RuntimeDir(), "daemon.pid") }

// SemanticErrorPath is where the daemon records why semantic search is failing.
func (c *Config) SemanticErrorPath() string {
	return filepath.Join(c.RuntimeDir(), "semantic.error")
}

// ModelsDir holds downloaded embedding models.
func (c *Config) ModelsDir() string { return filepath.Join(c.RuntimeDir(), "models") }

// Load reads Config from HIVEMIND_DATA_DIR, HIVEMIND_PORT, and
// HIVEMIND_EMBEDDING_DIM, falling back to defaults for any unset variable.
func Load() (*Config, error) {
	cfg := &Config{
		Port:         8420,
		EmbeddingDim: 768,
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	cfg.DataDir = filepath.Join(home, ".hivemind", "hivemind.db")

	if v := os.Getenv("HIVEMIND_DATA_DIR"); v != "" {
		cfg.DataDir = v
	}
	if v := os.Getenv("HIVEMIND_PORT"); v != "" {
		port, err := strconv.Atoi(v)
		if err != nil {
			return nil, err
		}
		cfg.Port = port
	}
	if v := os.Getenv("HIVEMIND_EMBEDDING_DIM"); v != "" {
		dim, err := strconv.Atoi(v)
		if err != nil {
			return nil, err
		}
		cfg.EmbeddingDim = dim
	}

	return cfg, nil
}
