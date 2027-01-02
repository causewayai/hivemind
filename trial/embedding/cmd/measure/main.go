// Command measure times and scores one provider, and prints the result as JSON.
// Run each provider in its own process, so that memory use is its own.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/causewayai/hivemind/internal/embedding"
	"github.com/causewayai/hivemind/trial/embedding/bert"
	"github.com/causewayai/hivemind/trial/embedding/eval"
	"github.com/causewayai/hivemind/trial/embedding/gomodel"
	"github.com/causewayai/hivemind/trial/embedding/keyword"
	"github.com/causewayai/hivemind/trial/embedding/models"
	"github.com/causewayai/hivemind/trial/embedding/ollama"
	"github.com/causewayai/hivemind/trial/embedding/ortmodel"
)

var (
	provider = flag.String("provider", "go", "go, ort, ollama or keyword")
	model    = flag.String("model", models.MiniLM.Name, "a name from the models package, or an Ollama model")
	dir      = flag.String("models", "", "directory fetch.sh saved the models in")
	library  = flag.String("ort", "", "ONNX Runtime shared library")
	url      = flag.String("url", "http://127.0.0.1:11434", "Ollama server")
	prefixes = flag.Bool("prefixes", true, "use the model card's query and document prefixes")
	soakRuns = flag.Int("soak", 0, "also embed this many texts and report memory after")
	once     = flag.Bool("once", false, "load, embed one text and exit, to time a cold start")
)

func main() {
	flag.Parse()
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func load(spec models.Spec, prefix string) (embedding.Provider, error) {
	switch *provider {
	case "go":
		return gomodel.NewWithPrefix(filepath.Join(*dir, spec.Name), spec, prefix)
	case "ort":
		return ortmodel.New(*library, filepath.Join(*dir, spec.Name), spec, prefix)
	case "ollama":
		return &ollama.Provider{URL: *url, Model: *model, Prefix: prefix}, nil
	}
	return nil, fmt.Errorf("unknown provider %q", *provider)
}

// specFor is how to run the model called name. Ollama may serve any model, but
// the in-process runtimes only run those in the models package.
func specFor(provider, name string) (models.Spec, error) {
	// An Ollama name such as "nomic-embed-text" takes the prefixes of the model
	// it is. One that matches none is given MiniLM's: no prefixes.
	for _, s := range models.All {
		if s.Name == name || provider == "ollama" && strings.HasPrefix(s.Name, strings.TrimSuffix(name, ":latest")+"-v") {
			return s, nil
		}
	}
	if provider == "ollama" {
		return models.MiniLM, nil
	}
	return models.Spec{}, fmt.Errorf("unknown model %q", name)
}

func run(ctx context.Context) error {
	if *provider == "keyword" {
		tmp, err := os.MkdirTemp("", "keyword")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(tmp) }()
		r, err := keyword.Evaluate(tmp)
		if err != nil {
			return err
		}
		return emit(map[string]any{"ranks": r.Ranks, "top1": r.Top1, "top3": r.Top3, "mrr": r.MRR})
	}

	spec, err := specFor(*provider, *model)
	if err != nil {
		return err
	}
	queryPrefix, docPrefix := spec.QueryPrefix, spec.DocPrefix
	if !*prefixes {
		queryPrefix, docPrefix = "", ""
	}

	start := time.Now()
	docs, err := load(spec, docPrefix)
	if err != nil {
		return err
	}
	loaded := time.Since(start)
	if _, err := docs.Embed(ctx, eval.Pairs[0].Memory); err != nil {
		return err
	}
	first := time.Since(start) - loaded
	if *once {
		return emit(map[string]any{"loadMS": ms(loaded), "firstEmbedMS": ms(first)})
	}

	queries := docs
	if queryPrefix != docPrefix {
		if queries, err = load(spec, queryPrefix); err != nil {
			return err
		}
	}
	r, err := eval.Evaluate(ctx, docs, queries)
	if err != nil {
		return err
	}

	// A long memory, about 200 words.
	var long []string
	for _, pair := range eval.Pairs[:15] {
		long = append(long, pair.Memory)
	}
	var times []time.Duration
	for range 5 {
		t := time.Now()
		if _, err := docs.Embed(ctx, strings.Join(long, " ")); err != nil {
			return err
		}
		times = append(times, time.Since(t))
	}
	slices.Sort(times)

	return emit(map[string]any{
		"provider": *provider, "model": *model, "prefixes": *prefixes, "dim": r.Dim,
		"loadMS": ms(loaded), "firstEmbedMS": ms(first),
		"memoryMS": ms(r.MemoryTime), "queryMS": ms(r.QueryTime), "longMS": ms(times[2]),
		"rssMB": rss(), // of this process; for Ollama the model is in the server's
		"ranks": r.Ranks, "top1": r.Top1, "top3": r.Top3, "mrr": r.MRR,
		"related": r.Related, "unrelated": r.Unrelated, "noAnswer": r.NoAnswer,
		"cutoffs": r.Cutoffs, "longTokens": tokens(spec, strings.Join(long, " ")), "rssSoakMB": soak(ctx, docs),
	})
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// tokens is how many ids the model is given for text.
func tokens(spec models.Spec, text string) int {
	tok, err := bert.NewTokenizer(filepath.Join(*dir, spec.Name), spec)
	if err != nil {
		return 0
	}
	ids, _, _ := tok.Inputs(text)
	return len(ids)
}

// soak embeds -soak texts of varying length and returns the memory held after,
// to see whether a long-running daemon would keep growing.
func soak(ctx context.Context, p embedding.Provider) int {
	words := strings.Fields(strings.Repeat(eval.Pairs[0].Memory+" ", 20))
	for i := range *soakRuns {
		if _, err := p.Embed(ctx, strings.Join(words[:1+i*7%len(words)], " ")); err != nil {
			log.Print(err)
			return 0
		}
	}
	return rss()
}

// rss is this process's resident memory in MB, or 0 where there is no ps.
func rss() int {
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())).Output()
	if err != nil {
		return 0
	}
	kb, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0
	}
	return kb / 1024
}

func emit(v any) error { return json.NewEncoder(os.Stdout).Encode(v) }
