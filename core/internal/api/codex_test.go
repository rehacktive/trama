package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"trama/core/internal/goal"
	"trama/core/internal/repository"
)

func TestCancelCodexRetainsPartialProposal(t *testing.T) {
	root, base := goalFixture(t)
	executable := filepath.Join(t.TempDir(), "codex-fixture")
	script := `#!/bin/sh
set -eu
test -d "$TMPDIR"
test "$TMPPREFIX" = "$TMPDIR/zsh"
printf '%s\n' '{"type":"turn.started"}'
printf '%s\n' 'partial proposal' > partial.txt
printf '%s\n' '{"type":"item.completed","item":{"type":"file_change","changes":[{"path":"partial.txt"}]}}'
sleep 30
`
	if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRAMA_CODEX_PATH", executable)
	api := New("test-token", t.TempDir())
	t.Cleanup(api.Close)
	project := responseAs[projectResponse](t, goalRequest(t, api, "POST", "/v1/projects/open", http.StatusOK, map[string]string{"path": root}))
	started := responseAs[goal.Info](t, goalRequest(t, api, "POST", "/v1/goals", http.StatusCreated,
		map[string]string{"projectId": project.ID, "agentId": "codex", "prompt": "Write a test file"}))
	if started.AgentID != "codex" || started.State != "running" {
		t.Fatalf("unexpected initial state: %+v", started)
	}
	path := "/v1/goals/" + started.ID
	taskPath := "/v1/projects/" + project.ID + "/tasks/" + started.ID
	goalRequest(t, api, "GET", path+"/diff", http.StatusConflict, nil)
	waitForTask(t, api, taskPath, func(info goal.Info) bool {
		for _, event := range info.Activity {
			if event.Kind == "file" {
				return true
			}
		}
		return false
	})
	stopping := responseAs[goal.Info](t, goalRequest(t, api, "POST", path+"/cancel", http.StatusOK, nil))
	if !stopping.StopRequested {
		t.Fatal("cancellation was not recorded")
	}
	finished := waitForTask(t, api, taskPath, func(info goal.Info) bool { return info.State == "review" })
	if finished.Outcome != "interrupted" {
		t.Fatalf("unexpected outcome: %s", finished.Outcome)
	}
	review := responseAs[repository.Proposal](t, goalRequest(t, api, "GET", path+"/diff", http.StatusOK, nil))
	if len(review.Files) != 1 || review.Files[0].Path != "partial.txt" || !strings.Contains(review.Files[0].Patch, "+partial proposal") {
		t.Fatalf("partial changes are missing: %+v", review)
	}
	goalRequest(t, api, "POST", path+"/discard", http.StatusOK, nil)
	assertOriginal(t, root, base)
}

func TestParallelTasksCanStopAndRestartIndependently(t *testing.T) {
	root, base := goalFixture(t)
	executable := filepath.Join(t.TempDir(), "codex-fixture")
	script := `#!/bin/sh
set -eu
if [ -f partial.txt ]; then
    prompt=$(cat)
    case "$prompt" in
        *"Continue from the existing changes in this worktree"*) ;;
        *) exit 1 ;;
    esac
    printf '%s\n' 'resumed proposal' >> partial.txt
    printf '%s\n' '{"type":"item.completed","item":{"id":"file","type":"file_change","changes":[{"path":"partial.txt"}]}}'
    printf '%s\n' '{"type":"turn.completed"}'
    exit 0
fi
printf '%s\n' 'partial proposal' > partial.txt
printf '%s\n' '{"type":"item.completed","item":{"id":"file","type":"file_change","changes":[{"path":"partial.txt"}]}}'
sleep 30
`
	if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRAMA_CODEX_PATH", executable)
	api := New("test-token", t.TempDir())
	t.Cleanup(api.Close)
	project := responseAs[projectResponse](t, goalRequest(t, api, "POST", "/v1/projects/open", http.StatusOK, map[string]string{"path": root}))
	projectPath := "/v1/projects/" + project.ID
	start := func(prompt string) goal.Info {
		t.Helper()
		return responseAs[goal.Info](t, goalRequest(t, api, "POST", "/v1/goals", http.StatusCreated,
			map[string]string{"projectId": project.ID, "agentId": "codex", "prompt": prompt}))
	}
	first, second := start("First task"), start("Second task")
	if first.ID == second.ID || first.WorktreePath == second.WorktreePath || first.WorktreePath == "" || second.WorktreePath == "" {
		t.Fatal("parallel tasks must have distinct worktrees")
	}
	firstTask, secondTask := projectPath+"/tasks/"+first.ID, projectPath+"/tasks/"+second.ID
	firstPath, secondPath := "/v1/goals/"+first.ID, "/v1/goals/"+second.ID
	for _, path := range []string{firstTask, secondTask} {
		waitForTask(t, api, path, func(info goal.Info) bool { return info.State == "running" && len(info.Activity) > 0 })
	}
	if snapshot := responseAs[projectResponse](t, goalRequest(t, api, "GET", projectPath, http.StatusOK, nil)); len(snapshot.Tasks) != 2 {
		t.Fatalf("project did not list both running tasks: %+v", snapshot.Tasks)
	}
	goalRequest(t, api, "POST", firstPath+"/restart", http.StatusConflict, nil)
	goalRequest(t, api, "POST", firstPath+"/cancel", http.StatusOK, nil)
	stopped := waitForTask(t, api, firstTask, func(info goal.Info) bool { return info.State == "review" })
	if stopped.Outcome != "interrupted" || stopped.WorktreePath != first.WorktreePath {
		t.Fatalf("stop lost the first task: %+v", stopped)
	}
	partial := responseAs[repository.Proposal](t, goalRequest(t, api, "GET", firstPath+"/diff", http.StatusOK, nil))
	goalRequest(t, api, "POST", firstPath+"/verify", http.StatusOK, map[string]string{"command": "true"})
	restarted := responseAs[goal.Info](t, goalRequest(t, api, "POST", firstPath+"/restart", http.StatusOK, nil))
	if restarted.ID != first.ID || restarted.WorktreePath != first.WorktreePath || restarted.State != "running" ||
		restarted.StopRequested || restarted.Revision != "" || restarted.Verification != nil {
		t.Fatalf("restart did not reset the execution on the same worktree: %+v", restarted)
	}
	finished := waitForTask(t, api, firstTask, func(info goal.Info) bool { return info.State == "review" })
	if finished.Outcome != "completed" || len(finished.Activity) <= len(stopped.Activity) {
		t.Fatalf("restart lost activity or failed: %+v", finished)
	}
	updated := responseAs[repository.Proposal](t, goalRequest(t, api, "GET", firstPath+"/diff", http.StatusOK, nil))
	if updated.Revision == partial.Revision || len(updated.Files) != 1 ||
		!strings.Contains(updated.Files[0].Patch, "+partial proposal") || !strings.Contains(updated.Files[0].Patch, "+resumed proposal") {
		t.Fatalf("restart did not preserve and extend partial changes: %+v", updated)
	}
	other := responseAs[goal.Info](t, goalRequest(t, api, "GET", secondTask, http.StatusOK, nil))
	if other.State != "running" || other.StopRequested {
		t.Fatalf("the second task was affected by stopping and restarting the first: %+v", other)
	}
	goalRequest(t, api, "POST", firstPath+"/discard", http.StatusOK, nil)
	goalRequest(t, api, "POST", firstPath+"/restart", http.StatusConflict, nil)
	if _, err := os.Stat(second.WorktreePath); err != nil {
		t.Fatalf("discard removed the other worktree: %v", err)
	}
	goalRequest(t, api, "POST", secondPath+"/cancel", http.StatusOK, nil)
	waitForTask(t, api, secondTask, func(info goal.Info) bool { return info.State == "review" })
	goalRequest(t, api, "POST", secondPath+"/discard", http.StatusOK, nil)
	assertOriginal(t, root, base)
}

func TestCodexSkillUsesWorktreeAndShowsReviewerResults(t *testing.T) {
	root, _ := goalFixture(t)
	const skill = "review-go-changes"
	const skillPath = ".agents/skills/" + skill + "/SKILL.md"
	executable := filepath.Join(t.TempDir(), "codex-fixture")
	script := `#!/bin/sh
set -eu
test -f .agents/skills/review-go-changes/SKILL.md
prompt=$(cat)
case "$prompt" in
  *'[$review-go-changes]('*'/checkout/.agents/skills/review-go-changes/SKILL.md)'*'Update Go code'*) ;;
  *) exit 1 ;;
esac
printf '%s\n' 'reviewed proposal' > change.go
cat <<'EOF'
{"type":"item.started","item":{"id":"a","type":"collab_tool_call","tool":"spawn_agent","sender_thread_id":"root-thread","prompt":"Go diff review: private assignment"}}
{"type":"item.completed","item":{"id":"a","type":"collab_tool_call","tool":"spawn_agent","status":"completed","receiver_thread_ids":["diff-thread"]}}
{"type":"item.completed","item":{"id":"b","type":"collab_tool_call","tool":"spawn_agent","status":"completed","receiver_thread_ids":["test-thread"],"sender_thread_id":"root-thread","prompt":"Go test coverage: private assignment"}}
EOF
while [ ! -f "$TRAMA_TEST_RELEASE_REVIEWERS" ]; do sleep 0.02; done
cat <<'EOF'
{"type":"item.completed","item":{"id":"wait","type":"collab_tool_call","tool":"wait","status":"completed","agents_states":{"diff-thread":{"status":"completed","message":"private result"},"test-thread":{"status":"errored"}}}}
{"type":"item.completed","item":{"id":"close","type":"collab_tool_call","tool":"close_agent","status":"completed","agents_states":{"diff-thread":{"status":"shutdown"}}}}
{"type":"item.completed","item":{"type":"agent_message","text":"Updated Go code and reviewed the diff."}}
{"type":"turn.completed"}
EOF
`
	writeFixture(t, executable, script)
	if err := os.Chmod(executable, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRAMA_CODEX_PATH", executable)
	releaseReviewers := filepath.Join(t.TempDir(), "release")
	t.Setenv("TRAMA_TEST_RELEASE_REVIEWERS", releaseReviewers)
	api := New("test-token", t.TempDir())
	t.Cleanup(api.Close)
	project := responseAs[projectResponse](t, goalRequest(t, api, "POST", "/v1/projects/open", http.StatusOK, map[string]string{"path": root}))
	request := map[string]string{"projectId": project.ID, "agentId": "codex", "skillId": skill, "prompt": "Update Go code"}
	goalRequest(t, api, "POST", "/v1/goals", http.StatusConflict, request)
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, skillPath)), 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(root, skillPath), "---\nname: review-go-changes\ndescription: Review a Go diff.\n---\nReview the current changes.\n")
	fixtureGit(t, root, "add", "--", skillPath)
	fixtureGit(t, root, "commit", "-m", "Add review skill")
	base := fixtureGit(t, root, "rev-parse", "HEAD")
	agents := responseAs[[]goal.Agent](t, goalRequest(t, api, "GET", "/v1/agents?projectId="+project.ID, http.StatusOK, nil))
	if len(agents[0].Skills) != 1 || agents[0].Skills[0].ID != skill {
		t.Fatalf("expected the committed skill for Codex: %+v", agents)
	}
	started := responseAs[goal.Info](t, goalRequest(t, api, "POST", "/v1/goals", http.StatusCreated, request))
	if started.SkillID != skill || started.Prompt != request["prompt"] {
		t.Fatalf("unexpected task objective or skill: %+v", started)
	}
	taskPath := "/v1/projects/" + project.ID + "/tasks/" + started.ID
	running := waitForTask(t, api, taskPath, func(info goal.Info) bool { return len(info.Activity) >= 2 })
	if running.Activity[0].State != "running" || running.Activity[1].State != "running" {
		t.Fatalf("starting a reviewer must leave its activity running: %+v", running.Activity)
	}
	writeFixture(t, releaseReviewers, "")
	finished := waitForTask(t, api, taskPath, func(info goal.Info) bool { return info.State == "review" })
	activity := finished.Activity
	if finished.Outcome != "completed" || finished.SkillID != skill || len(activity) != 4 ||
		activity[0].Message != "Correctness reviewer" || activity[0].State != "succeeded" ||
		activity[1].Message != "Test coverage reviewer" || activity[1].State != "failed" ||
		activity[0].ID != running.Activity[0].ID || activity[1].ID != running.Activity[1].ID {
		t.Fatalf("unexpected final activity: %+v", finished)
	}
	for _, event := range activity[:2] {
		if event.Kind != "subagent" || event.Detail != "Delegated by Codex" {
			t.Fatalf("unexpected reviewer details: %+v", event)
		}
	}
	path := "/v1/goals/" + started.ID
	review := responseAs[repository.Proposal](t, goalRequest(t, api, "GET", path+"/diff", http.StatusOK, nil))
	if len(review.Files) != 1 || review.Files[0].Path != "change.go" {
		t.Fatalf("expected one proposal with the reviewed change: %+v", review)
	}
	goalRequest(t, api, "POST", path+"/discard", http.StatusOK, nil)
	assertOriginal(t, root, base)
}

func waitForTask(t *testing.T, api http.Handler, path string, ready func(goal.Info) bool) goal.Info {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	var latest goal.Info
	for time.Now().Before(deadline) {
		latest = responseAs[goal.Info](t, goalRequest(t, api, "GET", path, http.StatusOK, nil))
		if ready(latest) {
			return latest
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for task: %+v", latest)
	return goal.Info{}
}
