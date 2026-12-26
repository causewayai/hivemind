package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/causewayai/hivemind/internal/cilog"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// recordRun writes the run-summary and failed-job memory entries for a log
// that is already saved at logPath.
func recordRun(ctx context.Context, gh func(context.Context, ...string) ([]byte, error),
	sess *mcp.ClientSession, repo, runID string, logOut []byte, logPath string) error {
	metaOut, err := gh(ctx, "run", "view", runID, "-R", repo, "--json",
		"workflowName,conclusion,headSha,headBranch,event,jobs")
	if err != nil {
		return fmt.Errorf("gh metadata fetch failed: %w", err)
	}
	var meta cilog.RunMeta
	if err := json.Unmarshal(metaOut, &meta); err != nil {
		return fmt.Errorf("parsing gh metadata: %w", err)
	}
	meta.Repo, meta.RunID = repo, runID

	tags := append(cilog.Tags(repo, runID, meta.WorkflowName, meta.HeadSHA, meta.StatusWord()), cilog.LogPathTag(logPath))
	if err := writeEntry(ctx, sess, writeArgs{
		content:    cilog.BuildRunSummary(meta),
		externalID: cilog.RunExternalID(repo, runID),
		project:    repoProject(repo),
		tags:       tags,
	}); err != nil {
		return fmt.Errorf("caching summary: %w", err)
	}
	for _, j := range meta.FailedJobs() {
		body := cilog.ExtractJobFailure(string(logOut), j.Name)
		if body == "" {
			body = fmt.Sprintf("job %q failed (no error lines isolated; see %s)", j.Name, logPath)
		}
		if err := writeEntry(ctx, sess, writeArgs{
			content:    body,
			externalID: cilog.JobExternalID(repo, runID, itoa64(j.DatabaseID)),
			project:    repoProject(repo),
			tags: []string{
				"repo:" + repo, "run_id:" + runID, "job:" + j.Name,
				"status:fail", cilog.LogPathTag(logPath),
			},
		}); err != nil {
			return fmt.Errorf("caching job failure: %w", err)
		}
	}
	return nil
}

type writeArgs struct {
	content    string
	externalID string
	project    string
	tags       []string
}

// repoProject turns gh's [HOST/]OWNER/REPO into a project name.
func repoProject(repo string) string {
	if strings.Count(repo, "/") == 1 {
		repo = "github.com/" + repo
	}
	return strings.ToLower(repo)
}

func writeEntry(ctx context.Context, sess *mcp.ClientSession, w writeArgs) error {
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "memory_write",
		Arguments: map[string]any{
			"session_id":  "hivemind-cli",
			"content":     w.content,
			"source":      cilog.Source,
			"scope":       "user",
			"source_type": "etl",
			"external_id": w.externalID,
			"project":     w.project,
			"tags":        w.tags,
		},
	})
	if err != nil {
		return err
	}
	if res.IsError {
		return fmt.Errorf("memory_write error result")
	}
	return nil
}

func itoa64(n int64) string { return strconv.FormatInt(n, 10) }
