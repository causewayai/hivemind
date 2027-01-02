package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/causewayai/hivemind/internal/memapi"
	"github.com/causewayai/hivemind/internal/project"
	"github.com/causewayai/hivemind/internal/textsafe"
)

const memoryUsage = `usage: hivemind memory <command> [flags]

  list                 newest memories first
  search <words>       search by keyword and, with the model, meaning
  show <id>            one memory in full (a unique start of the id is enough)
  add <text>           save a user memory (--project, --tag)
  tag <id> <tag>...    add tags (--remove takes them off)
  promote <id>         move a session memory to user memory
  delete <id>...       remove memories for good

flags for list and search:
  --project <name|.>   that project's memories and global ones (. = this directory)
  --scope <session|user>
  --tag <tag>          repeatable
  --source <name>
  --limit <n>          default 50
  --json`

type tagList []string

func (t *tagList) String() string     { return strings.Join(*t, ",") }
func (t *tagList) Set(v string) error { *t = append(*t, v); return nil }

// parseArgs parses flags wherever they appear and returns the other arguments.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var rest []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return rest, nil
		}
		rest, args = append(rest, args[0]), args[1:]
	}
}

// memoryClient starts the daemon if need be and returns a client for it.
func memoryClient(ctx context.Context) (memapi.Client, error) {
	sess, err := connectChecked(ctx)
	if err != nil {
		return memapi.Client{}, err
	}
	_ = sess.Close()
	port, err := readDaemonPort()
	if err != nil {
		return memapi.Client{}, err
	}
	return memapi.Client{Base: fmt.Sprintf("http://127.0.0.1:%d", port)}, nil
}

func runMemory(args []string) int {
	ctx := context.Background()
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, memoryUsage)
		return 2
	}
	verb := args[0]
	fs := flag.NewFlagSet("hivemind memory "+verb, flag.ContinueOnError)
	var f memapi.Filter
	var tags tagList
	fs.StringVar(&f.Project, "project", "", "")
	fs.StringVar(&f.Scope, "scope", "", "")
	fs.StringVar(&f.Source, "source", "", "")
	fs.IntVar(&f.Limit, "limit", 0, "")
	fs.Var(&tags, "tag", "")
	asJSON := fs.Bool("json", false, "")
	remove := fs.Bool("remove", false, "")
	fs.Usage = func() { fmt.Fprintln(os.Stderr, memoryUsage) }
	rest, err := parseArgs(fs, args[1:])
	if err != nil {
		return 2
	}
	f.Tags = tags
	if f.Project == "." {
		f.Project = project.Detect(ctx, ".")
	}

	var run func(memapi.Client) error
	switch {
	case verb == "list" && len(rest) == 0, verb == "search" && len(rest) > 0:
		f.Text = strings.Join(rest, " ")
		run = func(c memapi.Client) error {
			entries, err := c.List(ctx, f)
			if err != nil {
				return err
			}
			if *asJSON {
				for i := range entries {
					entries[i] = cleanEntry(entries[i])
				}
				return writeJSON(os.Stdout, entries)
			}
			return writeTable(os.Stdout, entries)
		}
	case verb == "show" && len(rest) == 1:
		run = func(c memapi.Client) error {
			e, err := c.Get(ctx, rest[0])
			if err != nil {
				return err
			}
			if *asJSON {
				return writeJSON(os.Stdout, cleanEntry(e))
			}
			return writeEntryText(os.Stdout, e)
		}
	case verb == "add" && len(rest) > 0:
		run = func(c memapi.Client) error {
			e, err := c.Add(ctx, memapi.NewEntry{Content: strings.Join(rest, " "), Project: f.Project, Tags: f.Tags})
			return report("added", e, err)
		}
	case verb == "tag" && len(rest) > 1:
		run = func(c memapi.Client) error {
			add, drop := rest[1:], []string(nil)
			if *remove {
				add, drop = nil, add
			}
			e, err := c.Tag(ctx, rest[0], add, drop)
			return report("tagged", e, err)
		}
	case verb == "promote" && len(rest) == 1:
		run = func(c memapi.Client) error {
			e, err := c.Promote(ctx, rest[0])
			return report("promoted", e, err)
		}
	case verb == "delete" && len(rest) > 0:
		run = func(c memapi.Client) error {
			// Look every id up first, so that a mistake in one deletes nothing.
			for _, id := range rest {
				if len(id) < memapi.MinChangeID {
					return fmt.Errorf("%q: give at least %d characters of the id", id, memapi.MinChangeID)
				}
				if _, err := c.Get(ctx, id); err != nil {
					return fmt.Errorf("%q: %w", id, err)
				}
			}
			for _, id := range rest {
				e, err := c.Delete(ctx, id)
				if err := report("deleted", e, err); err != nil {
					return fmt.Errorf("%q: %w", id, err)
				}
			}
			return nil
		}
	default:
		fmt.Fprintln(os.Stderr, memoryUsage)
		return 2
	}

	c, err := memoryClient(ctx)
	if err == nil {
		err = run(c)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "hivemind: %v\n", err)
		return 1
	}
	return 0
}

// report says which entry a change applied to.
func report(done string, e memapi.Entry, err error) error {
	if err != nil {
		return err
	}
	fmt.Printf("%s %s  %s\n", done, shortID(e.ID), oneLine(e.Content, 60))
	return nil
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// printable drops what would not show, or would drive the terminal.
func printable(s string) string { return textsafe.Clean(s) }

// cleanEntry is e with its text cleaned, for output that is not otherwise.
func cleanEntry(e memapi.Entry) memapi.Entry {
	e.Content, e.Source, e.Project = printable(e.Content), printable(e.Source), printable(e.Project)
	e.SessionID, e.ExternalID = printable(e.SessionID), printable(e.ExternalID)
	for i, t := range e.Tags {
		e.Tags[i] = printable(t)
	}
	return e
}

// oneLine flattens s and cuts it to at most n characters.
func oneLine(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(printable(s)), " "))
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return string(r)
}

func shortID(id string) string {
	return id[:min(len(id), 8)]
}

func writeTable(w io.Writer, entries []memapi.Entry) error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "ID\tSCOPE\tPROJECT\tSOURCE\tTAGS\tCONTENT")
	for _, e := range entries {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", shortID(e.ID), e.Scope,
			oneLine(e.Project, 40), oneLine(e.Source, 20), oneLine(strings.Join(e.Tags, ","), 30), oneLine(e.Content, 60))
	}
	return tw.Flush()
}

func writeEntryText(w io.Writer, e memapi.Entry) error {
	_, err := fmt.Fprintf(w, "id:       %s\nscope:    %s\nproject:  %s\nsession:  %s\nsource:   %s (%s)\n"+
		"external: %s\ntags:     %s\ncreated:  %s\n\n%s\n",
		e.ID, e.Scope, printable(e.Project), printable(e.SessionID), printable(e.Source), e.SourceType,
		printable(e.ExternalID), printable(strings.Join(e.Tags, ", ")), e.CreatedAt.Local().Format("2006-01-02 15:04"),
		printable(e.Content))
	return err
}
