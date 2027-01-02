package embedding

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Dim is the size of the local model's vectors. It belongs to the model, so no
// setting changes it.
const Dim = 384

// ErrNoModel means the local model is not loaded.
var ErrNoModel = errors.New("the embedding model is not loaded")

// File is one file of a model, pinned by size and hash.
type File struct {
	Name   string // in the model's directory
	Path   string // in the repository
	Size   int64
	SHA256 string
}

// Spec pins a model at one revision.
type Spec struct {
	ID       string
	Revision string
	Source   string // the host, as shown to the user
	Repo     string
	Licence  string
	BaseURL  string
	Files    []File
}

// MiniLM is the model Hivemind uses: all-MiniLM-L6-v2 with int8 weights. See
// docs/plans/2027-01-01-embedding-model-decision.md. The file named for arm64
// runs on any processor.
var MiniLM = Spec{
	ID:       "all-MiniLM-L6-v2",
	Revision: "1110a243fdf4706b3f48f1d95db1a4f5529b4d41",
	Source:   "huggingface.co",
	Repo:     "sentence-transformers/all-MiniLM-L6-v2",
	Licence:  "Apache-2.0",
	BaseURL:  "https://huggingface.co",
	Files: []File{
		{
			Name: "model.onnx", Path: "onnx/model_qint8_arm64.onnx", Size: 23026053,
			SHA256: "4278337fd0ff3c68bfb6291042cad8ab363e1d9fbc43dcb499fe91c871902474",
		},
		{
			Name: "tokenizer.json", Path: "tokenizer.json", Size: 466247,
			SHA256: "be50c3628f2bf5bb5e3a7f17b1f74611b2561a3a27eeab05e5aa30f411572037",
		},
	},
}

// Size is the total number of bytes to download.
func (s Spec) Size() (n int64) {
	for _, f := range s.Files {
		n += f.Size
	}
	return n
}

// Dir is where this revision of the model lives under models. Each revision has
// its own, so what the user agreed to download is never replaced by another.
func (s Spec) Dir(models string) string {
	return filepath.Join(models, s.ID+"-"+s.Revision)
}

// Installed reports whether every file is in dir with the pinned contents.
func (s Spec) Installed(dir string) bool {
	for _, f := range s.Files {
		if !f.verified(dir) {
			return false
		}
	}
	return true
}

func (f File) verified(dir string) bool {
	in, err := os.Open(filepath.Join(dir, f.Name))
	if err != nil {
		return false
	}
	defer func() { _ = in.Close() }()
	if info, err := in.Stat(); err != nil || info.Size() != f.Size {
		return false
	}
	h := sha256.New()
	_, err = io.Copy(h, in)
	return err == nil && hex.EncodeToString(h.Sum(nil)) == f.SHA256
}

// Download fetches the files missing from dir. A file appears there only once
// its hash has been checked. Call it only after the user has agreed.
func (s Spec) Download(ctx context.Context, client *http.Client, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, f := range s.Files {
		if f.verified(dir) {
			continue
		}
		url := strings.Join([]string{s.BaseURL, s.Repo, "resolve", s.Revision, f.Path}, "/")
		if err := f.download(ctx, client, url, dir); err != nil {
			return fmt.Errorf("%s: %w", f.Path, err)
		}
	}
	return nil
}

func (f File) download(ctx context.Context, client *http.Client, url, dir string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", url, res.Status)
	}

	out, err := os.CreateTemp(dir, f.Name+".*.part")
	if err != nil {
		return err
	}
	// After the rename there is nothing left to remove.
	defer func() {
		_ = out.Close()
		_ = os.Remove(out.Name())
	}()
	h := sha256.New()
	// One byte over, so that a longer file is seen to be wrong.
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(res.Body, f.Size+1))
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); n != f.Size || got != f.SHA256 {
		return fmt.Errorf("the file received is not the expected one (SHA-256 %s, want %s)", got, f.SHA256)
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(out.Name(), filepath.Join(dir, f.Name))
}
