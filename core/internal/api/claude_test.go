package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"trama/core/internal/goal"
	"trama/core/internal/projectdata"
	"trama/core/internal/repository"
)

func TestClaudeTaskUsesCommittedSkillAndProducesProposal(t *testing.T) {
	root, _ := goalFixture(t)
	const skillPath = ".claude/skills/check-change/SKILL.md"
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, skillPath)), 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(root, skillPath), "Review the changes.\n")
	fixtureGit(t, root, "add", "--", skillPath)
	fixtureGit(t, root, "commit", "-m", "Add Claude skill")
	base := fixtureGit(t, root, "rev-parse", "HEAD")
	cli := filepath.Join(t.TempDir(), "claude")
	writeFixture(t, cli, `#!/bin/sh
set -eu
test -d "$TMPDIR"
test "$TMPPREFIX" = "$TMPDIR/zsh"
test "$PWD" != "$TRAMA_TEST_PROJECT"
test -f .claude/skills/check-change/SKILL.md
case "$*" in *'--restricted --permission-mode dontAsk'*'"failIfUnavailable":true'*) ;; *) exit 1 ;; esac
case "$(cat)" in *'Read and follow .claude/skills/check-change/SKILL.md'*'Add a test file'*) ;; *) exit 1 ;; esac
cat <<'EOF'
{"type":"system","subtype":"init"}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"spawn","name":"Agent","input":{"subagent_type":"reviewer","run_in_background":true}}]}}
{"type":"system","subtype":"task_started","task_type":"local_agent","task_id":"review","tool_use_id":"spawn"}
{"type":"assistant","parent_tool_use_id":"spawn","message":{"content":[{"type":"text","text":"Private subagent message"}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"spawn","content":"Private initial tool output"}]},"tool_use_result":{"status":"async_launched"}}
{"type":"system","subtype":"task_notification","task_id":"review","status":"completed"}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"write","name":"Write","input":{"file_path":"test.txt","content":"Private file contents"}}]}}
EOF
printf '%s\n' 'Claude proposal' > test.txt
cat <<'EOF'
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"write"}]}}
{"type":"result","subtype":"success","is_error":false,"result":"Added a test file."}
EOF
`)
	if err := os.Chmod(cli, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRAMA_CLAUDE_PATH", cli)
	t.Setenv("TRAMA_TEST_PROJECT", root)
	api := New("test-token", t.TempDir())
	t.Cleanup(api.Close)
	project := responseAs[projectResponse](t, goalRequest(t, api, "POST", "/v1/projects/open", http.StatusOK, map[string]string{"path": root}))
	agents := responseAs[[]goal.Agent](t, goalRequest(t, api, "GET", "/v1/agents?projectId="+project.ID, http.StatusOK, nil))
	if len(agents) != 3 || agents[1].ID != "claude" || !agents[1].Available || len(agents[1].Skills) != 1 || agents[1].Skills[0].ID != "check-change" {
		t.Fatalf("Claude Code or its committed skill is missing: %+v", agents)
	}
	request := map[string]string{"projectId": project.ID, "agentId": "claude", "prompt": "Add a test file", "skillId": "check-change"}
	started := responseAs[goal.Info](t, goalRequest(t, api, "POST", "/v1/goals", http.StatusCreated, request))
	taskPath := "/v1/projects/" + project.ID + "/tasks/" + started.ID
	finished := waitForTask(t, api, taskPath, func(info goal.Info) bool { return info.State == "review" })
	if finished.AgentID != "claude" || finished.SkillID != "check-change" || finished.Outcome != "completed" || finished.Summary != "Added a test file." {
		t.Fatalf("unexpected task result: %+v", finished)
	}
	activity := finished.Activity
	if len(activity) != 4 || activity[1].Kind != "subagent" || activity[1].State != "succeeded" || activity[2].Kind != "file" || activity[2].Detail != "test.txt" {
		t.Fatalf("unexpected Claude Code activity: %+v", activity)
	}
	if strings.Contains(goalRequest(t, api, "GET", taskPath, http.StatusOK, nil).Body.String(), "Private") {
		t.Fatal("task history contains raw tool or subagent messages")
	}
	path := "/v1/goals/" + started.ID
	diff := responseAs[repository.Proposal](t, goalRequest(t, api, "GET", path+"/diff", http.StatusOK, nil))
	if len(diff.Files) != 1 || diff.Files[0].Path != "test.txt" || !strings.Contains(diff.Files[0].Patch, "+Claude proposal") {
		t.Fatalf("unexpected Claude Code proposal: %+v", diff)
	}
	goalRequest(t, api, "POST", path+"/discard", http.StatusOK, nil)
	assertOriginal(t, root, base)
}

func TestClaudeStreamsProgressBeforeCompleting(t *testing.T) {
	root, _ := goalFixture(t)
	signals := t.TempDir()
	dataRoot := t.TempDir()
	cli := filepath.Join(t.TempDir(), "claude")
	writeFixture(t, cli, `#!/bin/sh
set -eu
case "$*" in *--include-partial-messages*) ;; *) exit 1 ;; esac
cat >/dev/null
cat <<'EOF'
{"type":"system","subtype":"init"}
{"type":"stream_event","event":{"type":"message_start"}}
{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"thinking"}}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"Private thinking"}}}
EOF
while [ ! -f "$TRAMA_TEST_SIGNALS/explore" ]; do sleep 0.02; done
cat <<'EOF'
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"read","name":"Read","input":{"file_path":"edit.txt"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"read","content":"Private file content"}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"search","name":"Grep","input":{"path":"core","pattern":"Private search pattern"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"search","content":"Private search result"}]}}
{"type":"stream_event","event":{"type":"message_start"}}
{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"text"}}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"I found the configuration loader"}}}
{"type":"stream_event","parent_tool_use_id":"subagent","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Private subagent text"}}}
EOF
while [ ! -f "$TRAMA_TEST_SIGNALS/finish" ]; do sleep 0.02; done
cat <<'EOF'
{"type":"assistant","message":{"content":[{"type":"text","text":"I found the configuration loader."}]}}
{"type":"stream_event","event":{"type":"message_stop"}}
{"type":"result","subtype":"success","result":"Finished."}
EOF
`)
	if err := os.Chmod(cli, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRAMA_CLAUDE_PATH", cli)
	t.Setenv("TRAMA_TEST_SIGNALS", signals)
	handler := New("test-token", dataRoot)
	t.Cleanup(handler.Close)
	project := responseAs[projectResponse](t, goalRequest(t, handler, "POST", "/v1/projects/open", http.StatusOK, map[string]string{"path": root}))
	task := responseAs[goal.Info](t, goalRequest(t, handler, "POST", "/v1/goals", http.StatusCreated,
		map[string]string{"projectId": project.ID, "prompt": "Check the configuration", "agentId": "claude"}))
	path := "/v1/projects/" + project.ID + "/tasks/" + task.ID
	waitForTask(t, handler, path, func(info goal.Info) bool {
		return info.State == "running" && strings.Contains(info.LiveActivity, "analyzing the task")
	})
	writeFixture(t, filepath.Join(signals, "explore"), "")
	inProgress := waitForTask(t, handler, path, func(info goal.Info) bool {
		return info.State == "running" && info.LiveActivity == "I found the configuration loader"
	})
	if len(inProgress.Activity) != 3 || inProgress.Activity[1].Kind != "inspect" ||
		inProgress.Activity[1].Detail != "edit.txt" || inProgress.Activity[1].State != "succeeded" ||
		inProgress.Activity[2].Message != "Search project contents" || inProgress.Activity[2].Detail != "core" {
		t.Fatalf("read and search progress not shown: %+v", inProgress.Activity)
	}
	archiveFile := filepath.Join(projectdata.Directory(dataRoot, project.ID), "Tasks", task.ID+".json")
	archive, err := os.ReadFile(archiveFile)
	if err != nil || strings.Contains(string(archive), inProgress.LiveActivity) {
		t.Fatalf("partial progress should be transient: %v", err)
	}
	if body := goalRequest(t, handler, "GET", path, http.StatusOK, nil).Body.String(); strings.Contains(body, "Private") {
		t.Fatal("activity exposed private thinking, tool arguments, tool results, or subagent deltas")
	}
	writeFixture(t, filepath.Join(signals, "finish"), "")
	finished := waitForTask(t, handler, path, func(info goal.Info) bool { return info.State == "review" })
	if finished.LiveActivity != "" || finished.Summary != "Finished." ||
		len(finished.Activity) != 5 || finished.Activity[3].Message != "I found the configuration loader." {
		t.Fatalf("unexpected final progress: %+v", finished)
	}
}

func TestClaudeTaskAndBrainstormUseBedrockUserSettings(t *testing.T) {
	root, _ := goalFixture(t)
	config := t.TempDir()
	writeFixture(t, filepath.Join(config, "settings.json"), `{
		"env": {"CLAUDE_CODE_USE_BEDROCK":"1", "AWS_REGION":"eu-west-1", "ANTHROPIC_MODEL":"eu.anthropic.example", "ANTHROPIC_CUSTOM_HEADERS":"X-Amzn-Bedrock-GuardrailVersion: 1"}
	}`)
	for _, key := range []string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "AWS_REGION", "ANTHROPIC_MODEL", "ANTHROPIC_CUSTOM_HEADERS"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	cli := filepath.Join(t.TempDir(), "claude")
	writeFixture(t, cli, `#!/bin/sh
set -eu
test "$CLAUDE_CODE_USE_BEDROCK" = 1
test "$AWS_REGION" = eu-west-1
test "$ANTHROPIC_MODEL" = eu.anthropic.example
test "$ANTHROPIC_CUSTOM_HEADERS" = "X-Amzn-Bedrock-GuardrailVersion: 1"
case "$*" in *--restricted*) ;; *) exit 1 ;; esac
case "$(cat)" in
    *'Ask Bedrock'*) printf '%s\n' '{"type":"result","subtype":"success","structured_output":{"questions":["What should change?"]}}' ;;
    *'Run with Bedrock'*) printf '%s\n' '{"type":"result","subtype":"success","result":"Bedrock task completed."}' ;;
    *'Expired credentials'*)
        printf '%s\n' '{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["ExpiredTokenException (403)"]}'
        exit 1
        ;;
    *) exit 1 ;;
esac
`)
	if err := os.Chmod(cli, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRAMA_CLAUDE_PATH", cli)
	handler := New("test-token", t.TempDir())
	t.Cleanup(handler.Close)
	project := responseAs[projectResponse](t, goalRequest(t, handler, "POST", "/v1/projects/open", http.StatusOK, map[string]string{"path": root}))
	path := "/v1/projects/" + project.ID
	questions := responseAs[[]string](t, goalRequest(t, handler, "POST", path+"/brainstorm", http.StatusOK,
		map[string]string{"prompt": "Ask Bedrock", "agentId": "claude"}))
	if len(questions) != 1 || questions[0] != "What should change?" {
		t.Fatalf("unexpected Bedrock questions: %q", questions)
	}
	failed := goalRequest(t, handler, "POST", path+"/brainstorm", http.StatusBadGateway,
		map[string]string{"prompt": "Expired credentials", "agentId": "claude"}).Body.String()
	if !strings.Contains(failed, "aws sso login") || strings.Contains(failed, "claude auth login") {
		t.Fatalf("unexpected Bedrock error: %s", failed)
	}
	task := responseAs[goal.Info](t, goalRequest(t, handler, "POST", "/v1/goals", http.StatusCreated,
		map[string]string{"projectId": project.ID, "prompt": "Run with Bedrock", "agentId": "claude"}))
	finished := waitForTask(t, handler, path+"/tasks/"+task.ID, func(info goal.Info) bool { return info.State == "review" })
	if finished.Outcome != "completed" || finished.Summary != "Bedrock task completed." {
		t.Fatalf("unexpected Bedrock task result: %+v", finished)
	}
}
