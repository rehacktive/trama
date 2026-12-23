package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"trama/core/internal/goal"
	"trama/core/internal/repository"
)

func TestCodexExecutionProfileSurvivesReviewAndRecovery(t *testing.T) {
	root, _ := goalFixture(t)
	const skillPath = ".agents/skills/review-go-changes/SKILL.md"
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, skillPath)), 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(root, skillPath), "Review Go changes.\n")
	fixtureGit(t, root, "add", "--", skillPath)
	fixtureGit(t, root, "commit", "-m", "Add review skill")
	base := fixtureGit(t, root, "rev-parse", "HEAD")
	cli := filepath.Join(t.TempDir(), "codex")
	script := `#!/bin/sh
set -eu
case "$*" in *'model="gpt-6.2-sol"'*'model_reasoning_effort="high"'*) ;; *) exit 1 ;; esac
prompt=$(cat)
case "$prompt" in
    *'Ask Codex questions'*)
        case "$*" in *agents.default_subagent_model*) exit 1 ;; esac
        printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"questions\":[\"What should change?\"]}"}}' '{"type":"turn.completed"}'
        exit 0 ;;
esac
case "$*" in *'agents.default_subagent_model="gpt-6-luna"'*'agents.default_subagent_reasoning_effort="medium"'*) ;; *) exit 1 ;; esac
correctness=
coverage=
for arg in "$@"; do
    case "$arg" in
        agents.trama_correctness.config_file=*) correctness=${arg#*=} ;;
        agents.trama_test_coverage.config_file=*) coverage=${arg#*=} ;;
    esac
done
correctness=${correctness#\"}; correctness=${correctness%\"}
coverage=${coverage#\"}; coverage=${coverage%\"}
grep -qx 'model = "gpt-6.3-astra"' "$correctness"
grep -qx 'model_reasoning_effort = "high"' "$correctness"
grep -qx 'model = "gpt-6.1-sol"' "$coverage"
grep -qx 'model_reasoning_effort = "low"' "$coverage"
case "$prompt" in *'trama_correctness'*'trama_test_coverage'*) ;; *) exit 1 ;; esac
printf '%s\n' 'reviewed proposal' >> proposal.txt
cat <<'EOF'
{"type":"turn.started","model":"gpt-6.2-sol"}
{"type":"item.started","item":{"id":"a","type":"collab_tool_call","tool":"spawn_agent","agent_type":"trama_correctness","model":"gpt-6.3-astra","receiver_thread_ids":["review"]}}
{"type":"item.updated","item":{"id":"wait","type":"collab_tool_call","tool":"wait","agents_states":{"review":{"status":"running","model":"gpt-6.3-astra"}}}}
{"type":"item.completed","item":{"id":"wait","type":"collab_tool_call","tool":"wait","agents_states":{"review":{"status":"completed"}}}}
{"type":"item.completed","item":{"type":"agent_message","text":"Reviewed."}}
{"type":"turn.completed"}
EOF
`
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRAMA_CODEX_PATH", cli)
	data := t.TempDir()
	handler := New("test-token", data)
	t.Cleanup(handler.Close)
	open := map[string]string{"path": root}
	project := responseAs[projectResponse](t, goalRequest(t, handler, "POST", "/v1/projects/open", http.StatusOK, open))
	path := "/v1/projects/" + project.ID
	config := goal.ExecutionSettings{
		Primary:   goal.ModelSettings{Model: "gpt-6.2-sol", Effort: "high"},
		Subagents: goal.ModelSettings{Model: "gpt-6-luna", Effort: "medium"},
		ReviewGo: goal.ReviewGoModels{
			Correctness:  goal.ModelSettings{Model: "gpt-6.3-astra", Effort: "high"},
			TestCoverage: goal.ModelSettings{Model: "gpt-6.1-sol", Effort: "low"},
		},
	}
	profile := goal.ExecutionProfile{Codex: config}
	saved := responseAs[goal.ExecutionProfile](t, goalRequest(t, handler, "PUT", path+"/execution-profile", http.StatusOK, profile))
	if saved != profile {
		t.Fatalf("profile changed: %+v", saved)
	}
	questions := responseAs[[]string](t, goalRequest(t, handler, "POST", path+"/brainstorm", http.StatusOK,
		map[string]string{"agentId": "codex", "prompt": "Ask Codex questions"}))
	if len(questions) != 1 {
		t.Fatalf("unexpected questions: %v", questions)
	}
	started := responseAs[goal.Info](t, goalRequest(t, handler, "POST", "/v1/goals", http.StatusCreated,
		map[string]string{"projectId": project.ID, "agentId": "codex", "skillId": "review-go-changes", "prompt": "Review a change"}))
	taskPath := path + "/tasks/" + started.ID
	finished := waitForTask(t, handler, taskPath, func(info goal.Info) bool { return info.State == "review" })
	if finished.Outcome != "completed" || finished.Execution == nil || *finished.Execution != config ||
		len(finished.Activity) != 4 || finished.Activity[0].Model != "gpt-6.2-sol" ||
		finished.Activity[1].Model != "gpt-6.3-astra" || finished.Activity[1].RequestedModel != "gpt-6.3-astra" ||
		finished.Activity[1].Message != "Correctness reviewer" || finished.Activity[1].State != "succeeded" {
		t.Fatalf("unexpected task execution: %+v", finished)
	}
	goalPath := "/v1/goals/" + started.ID
	diff := responseAs[repository.Proposal](t, goalRequest(t, handler, "GET", goalPath+"/diff", http.StatusOK, nil))
	if len(diff.Files) != 1 || diff.Files[0].Path != "proposal.txt" {
		t.Fatalf("role configuration leaked into proposal: %+v", diff.Files)
	}
	// Change the defaults and reconstruct the runner from the archived task.
	goalRequest(t, handler, "PUT", path+"/execution-profile", http.StatusOK, goal.ExecutionProfile{})
	handler.Close()
	reopened := New("test-token", data)
	t.Cleanup(reopened.Close)
	snapshot := responseAs[projectResponse](t, goalRequest(t, reopened, "POST", "/v1/projects/open", http.StatusOK, open))
	if snapshot.ExecutionProfile == nil || *snapshot.ExecutionProfile != (goal.ExecutionProfile{}) {
		t.Fatal("new project defaults were not saved")
	}
	goalRequest(t, reopened, "POST", goalPath+"/restart", http.StatusOK, nil)
	restarted := waitForTask(t, reopened, taskPath, func(info goal.Info) bool { return info.State == "review" })
	if restarted.Execution == nil || *restarted.Execution != config || restarted.Outcome != "completed" {
		t.Fatalf("restarted task did not use its archived execution settings: %+v", restarted)
	}
	diff = responseAs[repository.Proposal](t, goalRequest(t, reopened, "GET", goalPath+"/diff", http.StatusOK, nil))
	goalRequest(t, reopened, "POST", goalPath+"/revise", http.StatusOK,
		map[string]string{"revision": diff.Revision, "feedback": "Review again"})
	revised := waitForTask(t, reopened, taskPath, func(info goal.Info) bool { return info.State == "review" })
	if revised.Outcome != "completed" || revised.Execution == nil || *revised.Execution != config {
		t.Fatalf("revision lost execution settings: %+v", revised)
	}
	goalRequest(t, reopened, "POST", goalPath+"/discard", http.StatusOK, nil)
	assertOriginal(t, root, base)
}

func TestClaudeExecutionOverrideAndReportedModel(t *testing.T) {
	root, _ := goalFixture(t)
	cli := filepath.Join(t.TempDir(), "claude")
	script := `#!/bin/sh
set -eu
case "$*" in *'--model eu.anthropic.custom --effort high'*) ;; *) exit 1 ;; esac
case "$(cat)" in
    *'Ask questions'*)
        test -z "$CLAUDE_CODE_SUBAGENT_MODEL_FORCE"
        printf '%s\n' '{"type":"result","subtype":"success","structured_output":{"questions":["What should change?"]}}'
        exit 0 ;;
esac
test "$CLAUDE_CODE_SUBAGENT_MODEL" = haiku
test "$CLAUDE_CODE_SUBAGENT_MODEL_FORCE" = 1
test "$CLAUDE_CODE_SUBAGENT_EFFORT" = medium
cat <<'EOF'
{"type":"system","subtype":"init","model":"eu.anthropic.custom"}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"spawn","name":"Agent","input":{"subagent_type":"Explore","model":"sonnet"}}]}}
{"type":"assistant","parent_tool_use_id":"spawn","message":{"model":"claude-haiku-resolved","content":[{"type":"text","text":"Private child text"}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"spawn"}]},"tool_use_result":{"status":"completed","resolvedModel":"claude-haiku-resolved"}}
{"type":"result","subtype":"success","result":"Finished."}
EOF
`
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRAMA_CLAUDE_PATH", cli)
	t.Setenv("CLAUDE_CODE_SUBAGENT_MODEL_FORCE", "")
	handler := New("test-token", t.TempDir())
	t.Cleanup(handler.Close)
	project := responseAs[projectResponse](t, goalRequest(t, handler, "POST", "/v1/projects/open", http.StatusOK, map[string]string{"path": root}))
	path := "/v1/projects/" + project.ID
	profile := goal.ExecutionProfile{Claude: goal.ExecutionSettings{Primary: goal.ModelSettings{Model: "opus"}}}
	goalRequest(t, handler, "PUT", path+"/execution-profile", http.StatusOK, profile)
	config := goal.ExecutionSettings{
		Primary:   goal.ModelSettings{Model: "eu.anthropic.custom", Effort: "high"},
		Subagents: goal.ModelSettings{Model: "haiku", Effort: "medium"},
	}
	questions := responseAs[[]string](t, goalRequest(t, handler, "POST", path+"/brainstorm", http.StatusOK,
		map[string]any{"agentId": "claude", "prompt": "Ask questions", "execution": config}))
	if len(questions) != 1 {
		t.Fatalf("unexpected questions: %v", questions)
	}
	started := responseAs[goal.Info](t, goalRequest(t, handler, "POST", "/v1/goals", http.StatusCreated,
		map[string]any{"projectId": project.ID, "agentId": "claude", "prompt": "Run with a custom model", "execution": config}))
	finished := waitForTask(t, handler, path+"/tasks/"+started.ID, func(info goal.Info) bool { return info.State == "review" })
	if finished.Outcome != "completed" || finished.Execution == nil || *finished.Execution != config ||
		len(finished.Activity) != 3 || finished.Activity[0].Model != "eu.anthropic.custom" ||
		finished.Activity[1].Model != "claude-haiku-resolved" || finished.Activity[1].RequestedModel != "sonnet" ||
		finished.Activity[1].State != "succeeded" {
		t.Fatalf("unexpected Claude execution: %+v", finished)
	}
	stored := responseAs[goal.ExecutionProfile](t, goalRequest(t, handler, "GET", path+"/execution-profile", http.StatusOK, nil))
	if stored != profile {
		t.Fatalf("task override changed project defaults: %+v", stored)
	}
	bad := config
	bad.Subagents.Effort = "ultra"
	goalRequest(t, handler, "POST", "/v1/goals", http.StatusBadRequest,
		map[string]any{"projectId": project.ID, "agentId": "claude", "prompt": "Invalid effort", "execution": bad})
	goalRequest(t, handler, "POST", "/v1/goals/"+started.ID+"/discard", http.StatusOK, nil)
}

func TestModelRoutingSettings(t *testing.T) {
	t.Setenv("TYPESAFE_API_KEY", "")
	dataRoot := t.TempDir()
	handler := New("test-token", dataRoot)
	t.Cleanup(handler.Close)
	const path = "/v1/model-routing"
	status := responseAs[goal.ModelRoutingStatus](t, goalRequest(t, handler, "GET", path, http.StatusOK, nil))
	if status.Configured || status.Profile != goal.RoutingBalanced {
		t.Fatal("unexpected configured status")
	}
	const fakeKey = "test-routing-secret"
	response := goalRequest(t, handler, "PUT", path, http.StatusOK, map[string]string{"apiKey": fakeKey})
	if strings.Contains(response.Body.String(), fakeKey) {
		t.Fatal("credential leaked into response")
	}
	status = responseAs[goal.ModelRoutingStatus](t, response)
	if !status.Configured {
		t.Fatal("key was not configured")
	}
	status = responseAs[goal.ModelRoutingStatus](t, goalRequest(t, handler, "PUT", path, http.StatusOK, map[string]string{"profile": "economy"}))
	if !status.Configured || status.Profile != goal.RoutingEconomy {
		t.Fatalf("profile update changed the key or failed: %+v", status)
	}
	if data, err := os.ReadFile(filepath.Join(dataRoot, "ModelRouting.json")); err != nil || strings.Contains(string(data), fakeKey) {
		t.Fatal("routing preferences were not saved or contain the credential")
	}
	goalRequest(t, handler, "PUT", path, http.StatusBadRequest, map[string]string{"profile": "unknown", "apiKey": ""})
	goalRequest(t, handler, "PUT", path, http.StatusBadRequest, map[string]string{"apiKey": "invalid key"})
	goalRequest(t, handler, "PUT", path, http.StatusBadRequest, map[string]string{})
	status = responseAs[goal.ModelRoutingStatus](t, goalRequest(t, handler, "GET", path, http.StatusOK, nil))
	if !status.Configured || status.Profile != goal.RoutingEconomy {
		t.Fatal("invalid update changed settings")
	}
	status = responseAs[goal.ModelRoutingStatus](t, goalRequest(t, handler, "PUT", path, http.StatusOK, map[string]string{"apiKey": ""}))
	if status.Configured || status.Profile != goal.RoutingEconomy {
		t.Fatal("removing the key changed the routing profile")
	}
	handler.Close()
	reopened := New("test-token", dataRoot)
	t.Cleanup(reopened.Close)
	status = responseAs[goal.ModelRoutingStatus](t, goalRequest(t, reopened, "GET", path, http.StatusOK, nil))
	if status.Configured || status.Profile != goal.RoutingEconomy {
		t.Fatalf("routing profile was not persisted independently of the key: %+v", status)
	}
}
