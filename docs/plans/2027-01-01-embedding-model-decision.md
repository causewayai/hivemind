# Local embedding model: built in, or Ollama? (issue #19)

## Decision

**Built into `hivemindd` by default.** Ollama is not required, and stays a
possible optional add-on. The model runs inside the daemon, but its files are
not bundled in the release archives: they are downloaded only after the user has
agreed.

| | |
|---|---|
| Model | `all-MiniLM-L6-v2`, int8 weights (Apache-2.0) |
| Vector size | **384** (`HIVEMIND_EMBEDDING_DIM` is 768 today, so #20 must re-index) |
| Runtime | Pure Go: `onnx-gomlx` on GoMLX's `go` backend (Apache-2.0). No shared library |
| How it reaches the user | Downloaded (23 MB) only after the user has been told which model is being fetched and has confirmed, at a fixed revision and checked against a SHA-256. No account or key |
| Input | cut at 256 tokens (the model card's limit), mean pooled, normalised to length 1 |

The team's answer on #19: do not bake the model in, and do not download it
without the user's knowledge. So:

- The user is told which model is being fetched, and confirms, before anything
  is downloaded.
- The daemon never downloads it on its own.
- Keyword search answers until the model is there.

None of this has been built. How the user is asked is not decided here.

Files, from `sentence-transformers/all-MiniLM-L6-v2` at revision
`1110a243fdf4706b3f48f1d95db1a4f5529b4d41`:

| File | SHA-256 |
|---|---|
| `onnx/model_qint8_arm64.onnx` | `4278337fd0ff3c68bfb6291042cad8ab363e1d9fbc43dcb499fe91c871902474` |
| `tokenizer.json` | `be50c3628f2bf5bb5e3a7f17b1f74611b2561a3a27eeab05e5aa30f411572037` |

The file named for arm64 is byte for byte the `avx512` one, and pure Go ran it
on arm64 and amd64 with the same test results.

**For #20:** this `tokenizer.json` asks for truncation and padding to 128
tokens. The trial's tokenizer (`go-huggingface` v0.4.58) ignores both, and
[`bert.go`](../../trial/embedding/bert/bert.go) makes the 256-token cut itself.
A library that follows the file would cut long memories at 128 unless that is
overridden.

## What it costs

- `hivemindd` grows by 26–42 MB (12–14 MB compressed).
- It holds about 116 MB with the int8 model just loaded, against 19 MB today.
- About 42 ms to embed a short memory, 27 ms a query and 274 ms a 256-token
  memory on an Apple M2. ONNX Runtime does the same work 25 to 40 times faster with
  these int8 weights, and about 8 times faster with the full ones.
- The main module must move from Go 1.26.12 to **Go 1.27**, which GoMLX needs.
- GoMLX is below 1.0 and releases often. #20 should keep its modules out of
  Dependabot's automerge, as the SQLite ones are, and keep a test that the
  vectors have not changed.

If embedding speed matters more than simple packaging, ONNX Runtime is the
alternative; see [what it would take](#what-onnx-runtime-would-take).

## Search quality

**These are not the recorded misses.** Issue #18 had no recorded misses (no
comments, and nothing in the repository), so the trial used 24 memory and
paraphrased query pairs and 10 queries that nothing answers, **written for this
trial** in [`trial/embedding/eval/pairs.go`](../../trial/embedding/eval/pairs.go)
before any model ran on them. The sample is small, written by the agent that ran
the trial, and heavy on rewording. Use it to compare, not to predict how often a
real search succeeds. Run it again on real misses when #18 has them.

| Search | Expected memory first | In top 3 | Mean reciprocal rank | Vector size |
|---|---|---|---|---|
| Keyword (today's FTS5) | 0 | **2** | 0.03 | – |
| all-MiniLM-L6-v2 | 18 | **22** | 0.84 | 384 |
| all-MiniLM-L6-v2 int8 | 18 | **22** | 0.84 | 384 |
| snowflake-arctic-embed-xs | 16 | 21 | 0.79 | 384 |
| nomic-embed-text-v1.5 | 16 | 21 | 0.77 | 768 |
| bge-small-en-v1.5 | 14 | 18 | 0.69 | 384 |

The last three were run with the query and document prefixes their model cards
give. Without them arctic fell to 18 in the top 3; `embedding.Provider` has no
way to tell a query from a memory, so a model that needs prefixes would change
the interface. MiniLM needs none.

Licences: MiniLM Apache-2.0, nomic Apache-2.0, bge-small MIT (from their Hugging
Face tags). The arctic repository had no licence tag; check it before using it.

### Distances, for the cutoff in #20

L2 distance between unit vectors (`vec0`'s default), int8 MiniLM. Full-size
MiniLM is the same to about three places.

| | min | p10 | median | p90 | max |
|---|---|---|---|---|---|
| Query to its own memory | 0.91 | 1.05 | 1.17 | 1.32 | 1.36 |
| Query to other memories | 1.06 | 1.28 | 1.39 | 1.46 | 1.53 |
| Unanswerable query to its nearest | 1.09 | 1.22 | 1.30 | 1.36 | 1.37 |

| Cutoff | Own memory kept (of 24) | Unanswerable queries that still get a result (of 10) | Other memories kept per query |
|---|---|---|---|
| 1.0 (today) | 1 | 0 | 0 |
| 1.1 | 5 | 1 | 0.04 |
| 1.2 | 16 | 1 | 0.4 |
| 1.25 | 20 | 2 | 1.3 |
| 1.3 | 21 | 5 | 3.4 |
| 1.35 | 22 | 8 | 7.5 |

**Today's cutoff of 1.0 would discard almost every right answer.** No cutoff
separates the two cleanly. 1.25 is a reasonable place to start, and #20 should
not rely on the cutoff alone when it combines keyword and semantic results.

## Runtimes

Apple M2, 16 GB, macOS (Darwin 25.6), Go 1.27.5, one text at a time, warm file
cache. Memory and query times are medians.

| | Pure Go | Pure Go int8 | ONNX Runtime | ONNX Runtime int8 | Ollama 0.40.21 |
|---|---|---|---|---|---|
| Embed a memory | 18 ms | 42 ms | 2.3 ms | 1.3 ms | 7.9 ms |
| Embed a query | 10 ms | 27 ms | 1.5 ms | 0.7 ms | 5.5 ms |
| Embed 256 tokens | 182 ms | 274 ms | 24 ms | 11 ms | 10 ms |
| Cold start to first vector | 0.08–0.12 s | 0.08–0.15 s | 0.17–0.30 s | not measured | 0.28 s (server already up) |
| Peak memory, measuring run | 363 MB | 182 MB | 227 MB | 124 MB | server 30 MB + model 150 MB |
| Idle `hivemindd`, just loaded | 324 MB | 116 MB | 111 MB | not measured | not measured |
| Model download | 91 MB | 23 MB | 91 MB | 23 MB | 45 MB |

Other models, memory / query time: bge-small 36 / 34 ms pure Go and 4.5 / 4.8 ms
ONNX Runtime; arctic-xs 19 / 16 and 3.2 / 4.3; nomic 283 / 138 and 31 / 23, with
a 547 MB file. Ollama's `nomic-embed-text` was 17 / 14 ms, 274 MB to download
and 373 MB for the model.

Memory did not grow over 1000 embeds of varying length (pure Go, full MiniLM:
138 MB afterwards). A few minutes idle, `ps` showed the daemon under 10 MB; on
macOS that is probably compressed or swapped pages, not freed memory.

### Binary size added to `hivemindd`

Bytes in millions, uncompressed and (gzipped).

| Target | Today | + pure Go | + ONNX Runtime binding | ONNX Runtime library |
|---|---|---|---|---|
| darwin arm64 | 16.2 (8.5) | +26.2 (+12.1) | +0.9 (+0.5) | 35.1 (9.8) |
| darwin amd64 | 17.0 (9.1) | +30.0 (+13.8) | +1.0 (+0.5) | 39.7 (11.5) |
| linux amd64 | 16.3 (8.2) | +27.7 (+11.6) | +0.9 (+0.5) | 22.3 (8.1) |
| windows amd64 | 22.0 (8.4) | +42.2 (+11.9) | +2.0 (+0.5) | 14.2 (5.4) |

`hivemind` (the CLI) does not embed and would not change.

## Platforms

`trial/embedding/build.sh` builds the daemon's own sources with each provider
linked in, with SQLite's cgo as today.

| Target | Built | Run |
|---|---|---|
| darwin arm64 | yes | yes, natively |
| darwin amd64 | yes (`clang -arch x86_64`) | yes, **under Rosetta**, not on an Intel Mac |
| linux amd64 | yes (cross-compiled in Docker) | yes, tests too, in an **emulated** Debian trixie container |
| windows amd64 | yes (MinGW cross-compile in Docker) | **no** |

`.github/workflows/embedding-trial.yml` builds, tests and measures on the four
runners that CI and releases use. **It had not run when this was written**; read
its result on the pull request before treating Windows, real Intel or real amd64
as working. Speed and memory on amd64 have not been measured at all.

### Intel macOS

- Pure Go has no platform library, so nothing is special about it.
- ONNX Runtime's last release with an Intel macOS build is **1.23.2**; 1.24 and
  later publish only arm64 for macOS. Staying on Intel means pinning the runtime
  there and `onnxruntime_go` at **v1.25.0** (later versions ask for a newer C
  API, which 1.23.2 refuses). GoMLX's modules require v1.26.0, so the trial
  needed a `replace` to hold it. 1.23.2's library needs macOS 13.4 or later.

## Release changes

`release.yml` runs only on tags, so none of this can be proven from a pull
request.

**Pure Go (recommended):** no change to `release.yml`, the archives, the
Homebrew formula or the Scoop manifest. `go.mod` moves to Go 1.27, which
`setup-go`'s `stable` already provides.

### What ONNX Runtime would take

- `release.yml`: download the pinned runtime for each target, check its hash,
  and add the library and Microsoft's licence notices to the `tar.gz` and `zip`.
- Homebrew formula: install the library (for example in `libexec`) and have the
  daemon look for it relative to its own resolved path, since `bin` is a symlink.
- Scoop manifest: nothing new if `onnxruntime.dll` sits beside the `.exe` in the
  zip. The DLL imports the Visual C++ runtime (`MSVCP140.dll`,
  `VCRUNTIME140.dll`), so the manifest would need to depend on
  `extras/vcredist2022` or the like. Load it by full path: Windows can have an
  older `onnxruntime.dll` of its own in `System32` (not checked here).
- Linux: the library needs glibc 2.27 and GLIBCXX 3.4.22 or later.
- `make install` and "build from source" would need the library too.

## Ollama

Quality is the same (the same MiniLM gives the same ranks), and it is fast
without adding anything to Hivemind. But it is a second program to install and
keep running (708 MB for the macOS app on this machine), and a model to pull.
Built in, the user only has to confirm one download. As an add-on it is about
60 lines
([`trial/embedding/ollama`](../../trial/embedding/ollama/ollama.go)). Nothing
here says whether to offer it; that can wait until someone wants a larger model.

## Not verified

- Anything on Windows beyond compiling; real Intel Mac or real amd64 hardware.
- Cold start with a cold disk cache.
- Asking the user, then downloading, checking and loading the model (not built).
- Concurrent embedding, and memory over days rather than 1000 embeds.
- `release.yml`, Homebrew and Scoop changes; code signing of a downloaded library.
- llama.cpp was not tried: ONNX Runtime stood for the cgo runtimes.
- Ollama's own server start, and its download size.

## Running the trial again

See [`trial/embedding/README.md`](../../trial/embedding/README.md).
