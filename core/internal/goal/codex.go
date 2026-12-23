package goal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

var ErrCodexUnavailable = errors.New("Codex CLI unavailable")

type CodexRunner struct {
	Executable      string
	kind            TaskKind
	reviewGoChanges bool
	execution       ExecutionSettings
	router          func() modelRouter
}

func resolveCodex() (CodexRunner, error) {
	if override := os.Getenv("TRAMA_CODEX_PATH"); override != "" {
		if filepath.IsAbs(override) {
			if executable, err := exec.LookPath(override); err == nil {
				return CodexRunner{Executable: executable}, nil
			}
		}
		return CodexRunner{}, ErrCodexUnavailable
	}
	if executable, err := exec.LookPath("codex"); err == nil {
		return CodexRunner{Executable: executable}, nil
	}
	const embedded = "ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex"
	candidates := []string{"/opt/homebrew/bin/codex", "/usr/local/bin/codex", filepath.Join("/Applications", embedded)}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".local/bin/codex"), filepath.Join(home, "Applications", embedded))
	}
	for _, candidate := range candidates {
		if executable, err := exec.LookPath(candidate); err == nil {
			return CodexRunner{Executable: executable}, nil
		}
	}
	return CodexRunner{}, ErrCodexUnavailable
}

func (runner CodexRunner) Run(ctx context.Context, directory, prompt string, emit func(ActivityUpdate)) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, taskRuntime)
	defer cancel()
	scratch, err := os.MkdirTemp(filepath.Dir(directory), "codex-temp-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(scratch)
	args := []string{
		"--ask-for-approval", "never",
		"-c", "sandbox_workspace_write.network_access=false",
		"-c", "sandbox_workspace_write.exclude_slash_tmp=true",
		"-c", "sandbox_workspace_write.exclude_tmpdir_env_var=true",
		"-c", "sandbox_workspace_write.writable_roots=[" + strconv.Quote(scratch) + "]",
	}
	var routingPrompt string
	if runner.execution.Automatic && runner.router != nil {
		model, url, closeRouter := prepareModelRouting(ctx, runner.router(), prompt, emit)
		defer closeRouter()
		runner.execution.Primary = model
		if url != "" {
			args = append(args, "-c", "mcp_servers."+routingServerName+".url="+strconv.Quote(url),
				"-c", "mcp_servers."+routingServerName+".tool_timeout_sec=15",
				"-c", "mcp_servers."+routingServerName+".default_tools_approval_mode=\"approve\"",
				"-c", "mcp_servers."+routingServerName+".supports_parallel_tool_calls=true",
				"-c", "mcp_servers."+routingServerName+".enabled_tools=["+strconv.Quote(routingToolName)+"]",
				"-c", "developer_instructions="+strconv.Quote(routingInstructions))
			routingPrompt = "\n" + routingInstructions
		}
	}
	args = append(args, codexModelOptions(runner.execution.Primary, "model", "model_reasoning_effort")...)
	args = append(args, codexModelOptions(runner.execution.Subagents, "agents.default_subagent_model", "agents.default_subagent_reasoning_effort")...)
	roleArgs, roleInstructions, err := runner.reviewRoles(scratch)
	if err != nil {
		return "", err
	}
	args = append(args, roleArgs...)
	args = append(args, "exec", "--sandbox", "workspace-write", "--ignore-user-config", "--ephemeral", "--color", "never", "--json", "--cd", directory, "-")
	cmd := localCommand(ctx, runner.Executable, args...)
	cmd.Dir = directory
	// zsh uses TMPPREFIX for heredocs and process substitutions.
	cmd.Env = append(cmd.Environ(), "TMPDIR="+scratch, "TMPPREFIX="+filepath.Join(scratch, "zsh"))
	instructions := taskInstructionsFor(runner.kind)
	if runner.reviewGoChanges {
		skillPath, err := filepath.EvalSymlinks(filepath.Join(directory, reviewGoSkillPath))
		if err != nil {
			return "", runnerFailure("The Review Go Changes skill is missing from this task's worktree.")
		}
		instructions += "\nUse [$" + reviewGoSkillID + "](" + skillPath + ") to complete the objective. Read " + reviewGoSkillPath + " in this worktree if needed."
		instructions += roleInstructions
	}
	cmd.Stdin = strings.NewReader(instructions + routingPrompt + "\n\nObjective:\n" + prompt)
	message, err := runCodexCommand(ctx, cancel, cmd, emit, "Codex encountered an error. Review the diff for changes made so far.", false)
	if err == nil && message == "" {
		message = "Codex finished. Review the diff and test results."
		if !runner.kind.IsDevelopment() {
			message = "Codex finished. Review the task result."
		}
	}
	return message, err
}

func codexModelOptions(config ModelSettings, modelKey, effortKey string) []string {
	var args []string
	if config.Model != "" {
		args = append(args, "-c", modelKey+"="+strconv.Quote(config.Model))
	}
	if config.Effort != "" {
		args = append(args, "-c", effortKey+"="+strconv.Quote(config.Effort))
	}
	return args
}

func (runner CodexRunner) reviewRoles(scratch string) ([]string, string, error) {
	if !runner.reviewGoChanges {
		return nil, "", nil
	}
	roles := []struct {
		name   string
		label  string
		config ModelSettings
	}{
		{"trama_correctness", "correctness reviewer", runner.execution.ReviewGo.Correctness},
		{"trama_test_coverage", "test coverage reviewer", runner.execution.ReviewGo.TestCoverage},
	}
	var args []string
	var instructions string
	for _, role := range roles {
		if role.config == (ModelSettings{}) {
			continue
		}
		var config strings.Builder
		if role.config.Model != "" {
			fmt.Fprintf(&config, "model = %s\n", strconv.Quote(role.config.Model))
		}
		if role.config.Effort != "" {
			fmt.Fprintf(&config, "model_reasoning_effort = %s\n", strconv.Quote(role.config.Effort))
		}
		path := filepath.Join(scratch, role.name+".toml")
		if err := os.WriteFile(path, []byte(config.String()), 0600); err != nil {
			return nil, "", err
		}
		args = append(args,
			"-c", "agents."+role.name+".description="+strconv.Quote("Review Go Changes "+role.label),
			"-c", "agents."+role.name+".config_file="+strconv.Quote(path))
		instructions += "\nFor the " + role.label + " defined by that skill, spawn the custom agent `" + role.name + "`. Preserve the assignment and prompt prefix specified by the skill."
	}
	return args, instructions, nil
}

func runCodexCommand(ctx context.Context, cancel context.CancelFunc, cmd *exec.Cmd, emit func(ActivityUpdate), fallback runnerFailure, structured bool) (string, error) {
	stderr := &testOutput{}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		_ = stdout.Close()
		return "", fmt.Errorf("start Codex: %w", err)
	}
	stream, readErr := readCodex(stdout, cmd.Dir, emit)
	if readErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", runnerFailure("Codex reached the run time limit.")
	}
	if readErr != nil || waitErr != nil || stream.failed || !stream.completed {
		return "", codexError(stream.diagnostic+"\n"+stderr.buffer.String(), fallback)
	}
	if structured {
		return stream.rawFinalMessage, nil
	}
	return stream.finalMessage, nil
}

func codexError(diagnostic string, fallback runnerFailure) error {
	text := strings.ToLower(diagnostic)
	switch {
	case strings.Contains(text, "unauthorized"), strings.Contains(text, "not logged in"), strings.Contains(text, "token refresh"), strings.Contains(text, "401"):
		return runnerFailure("Sign in to Codex by running `codex login`, then try again.")
	case strings.Contains(text, "usage limit"), strings.Contains(text, "rate limit"), strings.Contains(text, "quota"), strings.Contains(text, "429"):
		return runnerFailure("Codex reached a usage limit. Try again when usage is available.")
	case strings.Contains(text, "unexpected argument"), strings.Contains(text, "unrecognized subcommand"), strings.Contains(text, "invalid value"):
		return runnerFailure("This version of the Codex CLI does not support Trama's options. Update the CLI and try again.")
	case strings.Contains(text, "connection"), strings.Contains(text, "disconnected"), strings.Contains(text, "network"):
		return runnerFailure("Codex could not connect. Check your network connection and try again.")
	default:
		return fallback
	}
}

type codexStream struct {
	finalMessage    string
	rawFinalMessage string
	diagnostic      string
	completed       bool
	failed          bool
	spawns          map[string]*ActivityUpdate
	subagents       map[string]*ActivityUpdate
	commands        map[string]string
	model           string
}

type codexEvent struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Model   string `json:"model"`
	Error   struct {
		Message string `json:"message"`
	} `json:"error"`
	Item struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Text     string `json:"text"`
		Command  string `json:"command"`
		Status   string `json:"status"`
		Output   string `json:"aggregated_output"`
		ExitCode *int   `json:"exit_code"`
		codexCollaboration
		Changes []struct {
			Path string `json:"path"`
			Kind string `json:"kind"`
		} `json:"changes"`
	} `json:"item"`
}

func readCodex(input io.Reader, directory string, emit func(ActivityUpdate)) (codexStream, error) {
	canonical, _ := filepath.EvalSymlinks(directory)
	roots := []string{directory, canonical}
	stream := codexStream{commands: make(map[string]string)}
	err := readJSONLines(input, 2<<20, func(line []byte) {
		var event codexEvent
		if json.Unmarshal(line, &event) == nil {
			stream.consume(event, roots, emit)
		}
	})
	return stream, err
}

func (stream *codexStream) consume(event codexEvent, roots []string, emit func(ActivityUpdate)) {
	if event.Item.Type == "collab_tool_call" {
		stream.consumeCollaboration(event, emit)
		return
	}
	switch event.Type {
	case "thread.started":
		if modelID.MatchString(event.Model) {
			stream.model = event.Model
		}
	case "turn.started":
		if modelID.MatchString(event.Model) {
			stream.model = event.Model
		}
		emit(ActivityUpdate{Kind: "status", Message: "Codex started working.", Model: stream.model})
	case "turn.completed":
		stream.completed = true
	case "turn.failed":
		stream.failed = true
		stream.diagnostic = event.Error.Message
	case "error":
		stream.diagnostic = event.Message
	case "item.started":
		if event.Item.Type == "command_execution" && event.Item.ID != "" {
			stream.commands[event.Item.ID] = event.Item.Command
			emit(event.commandActivity(running))
		}
	case "item.completed":
		switch event.Item.Type {
		case "agent_message":
			if summary := displayText(event.Item.Text, 6000); summary != "" {
				stream.finalMessage = summary
				stream.rawFinalMessage = ""
				if len(event.Item.Text) <= maxResultBytes {
					stream.rawFinalMessage = event.Item.Text
				}
				emit(ActivityUpdate{Kind: "message", Message: displayText(summary, 1200)})
			}
		case "file_change":
			event.emitFileActivity(roots, emit)
		case "command_execution":
			if event.Item.Command == "" {
				event.Item.Command = stream.commands[event.Item.ID]
			}
			delete(stream.commands, event.Item.ID)
			state := "finished"
			if event.Item.Status == "failed" || (event.Item.ExitCode != nil && *event.Item.ExitCode != 0) {
				state = "failed"
			} else if event.Item.ExitCode != nil {
				state = "succeeded"
			}
			emit(event.commandActivity(state))
		}
	}
}

func displayText(value string, limit int) string {
	value = strings.TrimSpace(strings.Map(func(char rune) rune {
		if unicode.IsControl(char) && char != '\n' && char != '\t' {
			return -1
		}
		return char
	}, value))
	chars := []rune(value)
	if len(chars) > limit {
		return string(chars[:limit]) + "…"
	}
	return value
}
