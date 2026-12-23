package goal

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCodexStreamKeepsFailedCommandDetailsAndSkipsRoutineToolData(t *testing.T) {
	input := strings.Join([]string{
		`{"type":"turn.started"}`,
		`{"type":"item.completed","item":{"type":"reasoning","text":"internal"}}`,
		`{"type":"item.started","item":{"id":"a","type":"command_execution","command":"rg absent_file"}}`,
		"{\"type\":\"item.started\",\"item\":{\"id\":\"b\",\"type\":\"command_execution\",\"command\":\"/bin/zsh -lc 'GOCACHE=private_cache go test -coverprofile=private_argument ./...'\"}}",
		`{"type":"item.completed","item":{"id":"b","type":"command_execution","aggregated_output":"private output","exit_code":0}}`,
		`{"type":"item.completed","item":{"id":"a","type":"command_execution","aggregated_output":"operation not permitted: absent_file","exit_code":1}}`,
		`{"type":"item.completed","item":{"type":"command_execution","aggregated_output":"` + strings.Repeat("x", 2<<20) + `"}}`,
		`{"type":"item.completed","item":{"type":"file_change","changes":[{"path":"/checkout/slug.go","kind":"add"},{"path":"slug_test.go","kind":"update"}]}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"Updated slug.go"}}`,
		`{"type":"turn.completed"}`,
	}, "\n")
	var goal execution
	result, err := readCodex(strings.NewReader(input), "/checkout", goal.addEvent)
	if err != nil || !result.completed || result.failed || result.finalMessage != "Updated slug.go" {
		t.Fatalf("unexpected result: %+v, %v", result, err)
	}
	activity := goal.info.Activity
	if len(activity) != 5 || activity[1].Message != "Search the project" || activity[1].State != "failed" ||
		activity[1].ExitCode == nil || *activity[1].ExitCode != 1 || activity[1].Detail != "Permission denied while running the command." ||
		activity[1].Command != "rg absent_file" || activity[1].Output != "operation not permitted: absent_file" ||
		activity[2].Message != "Go test coverage" || activity[2].Kind != "check" || activity[2].State != "succeeded" ||
		activity[2].Command != "" || activity[2].Output != "" ||
		activity[3].Message != "2 files updated" || activity[3].Detail != "slug.go · slug_test.go" {
		t.Fatalf("unexpected activity: %+v", activity)
	}
	stored, err := json.Marshal(activity)
	if err != nil {
		t.Fatal(err)
	}
	for _, excluded := range []string{"private_argument", "private_cache", "private output", "internal", "/checkout"} {
		if strings.Contains(string(stored), excluded) {
			t.Fatalf("activity exposes %q: %s", excluded, stored)
		}
	}
	var restored []Activity
	if err := json.Unmarshal(stored, &restored); err != nil || len(restored) != len(activity) ||
		restored[1].Command != activity[1].Command || restored[1].Output != activity[1].Output {
		t.Fatalf("failed command details were not preserved in the task archive: %v", err)
	}
}

func TestCodexStreamKeepsEndsOfLongFailedCommandOutput(t *testing.T) {
	input := `{"type":"item.completed","item":{"id":"a","type":"command_execution","command":"go test","aggregated_output":"begin\n` +
		strings.Repeat("x", 300000) + `\nFAIL: expected 1, got 2","exit_code":1}}`
	var task execution
	_, err := readCodex(strings.NewReader(input), "/checkout", task.addEvent)
	if err != nil || len(task.info.Activity) != 1 {
		t.Fatalf("long failure was not recorded: %v", err)
	}
	event := task.info.Activity[0]
	if event.Kind != "check" || event.State != "failed" || event.Command != "go test" ||
		!strings.HasPrefix(event.Output, "begin") || !strings.HasSuffix(event.Output, "FAIL: expected 1, got 2") ||
		!strings.Contains(event.Output, "output truncated") || len(event.Output) > 17*1024 {
		t.Fatal("long failure did not retain bounded, useful output")
	}
}

func TestCodexSandboxDenialHasDiagnostic(t *testing.T) {
	diagnostic := commandDiagnostic("Command denied by sandbox", nil)
	if !strings.Contains(diagnostic, "sandbox denied") {
		t.Fatalf("missing sandbox diagnostic: %q", diagnostic)
	}
}

func TestCommandActivityPreservesImportantEventsAndSnapshots(t *testing.T) {
	var task execution
	task.addEvent(ActivityUpdate{Kind: "message", Message: "I am checking the project."})
	task.addEvent(ActivityUpdate{Kind: "check", Message: "Go tests", State: running, itemID: "test"})
	previous := task.info.Activity
	for i := 0; i < 95; i++ {
		task.addEvent(ActivityUpdate{Kind: "command", Message: "Search the project", State: "succeeded"})
	}
	task.addEvent(ActivityUpdate{Kind: "command", State: "succeeded", itemID: "test"})
	if len(task.info.Activity) != 80 || task.info.Activity[0].Kind != "message" || task.info.Activity[1].Kind != "check" ||
		task.info.Activity[1].ID != previous[1].ID || task.info.Activity[1].State != "succeeded" || previous[1].State != running {
		t.Fatalf("activity update lost an important event or modified a snapshot: %+v", task.info.Activity[:2])
	}
	task.addEvent(ActivityUpdate{Kind: "command", Message: "Shell command", State: running, itemID: "unfinished"})
	beforeStop := task.info.Activity
	task.finishActivity(interrupted)
	if task.info.Activity[len(task.info.Activity)-1].State != interrupted || beforeStop[len(beforeStop)-1].State != running {
		t.Fatal("unfinished command was not marked as interrupted without modifying its previous snapshot")
	}
}

func TestCommandLabelAvoidsGuessingAcrossShellExpressions(t *testing.T) {
	for _, command := range []string{"echo go test", "go test || true", "/bin/bash -lc 'go test && true'"} {
		if kind, label := commandLabel(command); kind != "command" || label != "Shell command" {
			t.Fatalf("misclassified %q as %s, %s", command, kind, label)
		}
	}
}
