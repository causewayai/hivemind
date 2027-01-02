package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"

	"github.com/mattn/go-isatty"

	"github.com/causewayai/hivemind/internal/embedding"
)

const modelUsage = `usage: hivemind model download [--yes]
downloads the embedding model that semantic search needs, after asking.
--yes downloads without asking, for use with no terminal.`

// Tests replace these.
var (
	modelSpec            = embedding.MiniLM
	modelInput io.Reader = os.Stdin
	atTerminal           = func() bool { return isTerminal(os.Stdin) && isTerminal(os.Stdout) }
)

// isTerminal includes the pipes that Git Bash uses for its terminal.
func isTerminal(f *os.File) bool {
	return isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd())
}

// modelDir is where the daemon looks for the model.
func modelDir() string { return modelSpec.Dir(modelsDir()) }

// semanticOff is what to say when the model is not there, or "".
func semanticOff() string {
	if modelSpec.Installed(modelDir()) {
		return ""
	}
	return "semantic search is off: run `hivemind model download` to turn it on"
}

// semanticFailing is what the running daemon says is wrong with semantic search,
// or "".
func semanticFailing() string {
	b, err := os.ReadFile(semanticErrorPath())
	if err != nil {
		return ""
	}
	return "semantic search is failing: " + string(b)
}

func runModel(args []string) int {
	yes := len(args) == 2 && args[1] == "--yes"
	if len(args) == 0 || args[0] != "download" || len(args) > 2 || (len(args) == 2 && !yes) {
		fmt.Fprintln(os.Stderr, modelUsage)
		return 2
	}
	if modelSpec.Installed(modelDir()) {
		fmt.Printf("%s is already downloaded, in %s\n", modelSpec.ID, modelDir())
		return 0
	}
	code := offerModel(yes)
	if code == 0 {
		// An older daemon would not pick the model up.
		warnIfDaemonIsOld(context.Background())
	}
	return code
}

// offerModel says what would be downloaded, and downloads it only if yes is set
// or the user agrees at a terminal.
func offerModel(yes bool) int {
	fmt.Printf(`Semantic search needs an embedding model, which runs on this machine.
  model:    %s (revision %s)
  source:   %s/%s
  size:     %.1f MB
  licence:  %s
  saved in: %s
`, modelSpec.ID, modelSpec.Revision, modelSpec.Source, modelSpec.Repo,
		float64(modelSpec.Size())/1e6, modelSpec.Licence, modelDir())
	if !yes {
		if !atTerminal() {
			fmt.Fprintln(os.Stderr, "hivemind: nothing downloaded: there is no terminal to ask at; use `hivemind model download --yes`")
			return 1
		}
		fmt.Print("Download it? [y/N] ")
		answer, _ := bufio.NewReader(modelInput).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Println("nothing downloaded")
			return 1
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := modelSpec.Download(ctx, http.DefaultClient, modelDir()); err != nil {
		fmt.Fprintf(os.Stderr, "hivemind: %v\n", err)
		return 1
	}
	fmt.Println("downloaded and verified; a running daemon picks it up by itself")
	return 0
}
