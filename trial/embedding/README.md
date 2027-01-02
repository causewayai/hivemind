# Embedding model trial (issue #19)

Throwaway code behind
[the decision](../../docs/plans/2027-01-01-embedding-model-decision.md). It is a
Go module of its own, so nothing here reaches the daemon, its `go.mod` or a
release. Delete it, and `.github/workflows/embedding-trial.yml`, once #20 is
built.

Needs Go 1.27, a C compiler, and for the ONNX Runtime provider the
[1.23.2 library](https://github.com/microsoft/onnxruntime/releases/tag/v1.23.2).

```bash
cd trial/embedding
./fetch.sh "$HOME/trial-models"          # about 900 MB
export HIVEMIND_TRIAL_MODELS="$HOME/trial-models"
export HIVEMIND_TRIAL_ORT=/path/to/libonnxruntime.1.23.2.dylib
export CGO_CFLAGS="-I$(cd ../.. && go list -m -f '{{.Dir}}' github.com/mattn/go-sqlite3)"

go test -tags sqlite_fts5 ./...
go build -tags sqlite_fts5 -o /tmp/measure ./cmd/measure
/tmp/measure -provider keyword
/tmp/measure -provider go  -models "$HIVEMIND_TRIAL_MODELS" -soak 1000
/tmp/measure -provider ort -models "$HIVEMIND_TRIAL_MODELS" -ort "$HIVEMIND_TRIAL_ORT"
/tmp/measure -provider ollama -model all-minilm   # needs `ollama pull all-minilm`
./build.sh /tmp/hivemindd-trial           # the daemon with each provider linked in
```

| Path | What it is |
|---|---|
| `gomodel` | `embedding.Provider` in pure Go |
| `ortmodel` | `embedding.Provider` on ONNX Runtime (cgo) |
| `ollama` | `embedding.Provider` over Ollama's HTTP API |
| `eval`, `keyword` | the query pairs, scoring, and the keyword baseline |
| `build.sh`, `link` | links a provider into the daemon, for size and platform checks |
