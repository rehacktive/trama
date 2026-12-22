package goal

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var ErrClaudeUnavailable = errors.New("Claude Code CLI unavailable")

const claudeSkillDirectory = ".claude/skills"

var claudeSkillName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

type claudeRunner struct {
	executable   string
	kind         TaskKind
	gitDirectory string
	skillPath    string
	execution    ExecutionSettings
	router       func() modelRouter
}

func resolveClaude() (claudeRunner, error) {
	if override := os.Getenv("TRAMA_CLAUDE_PATH"); override != "" {
		if filepath.IsAbs(override) {
			if executable, err := exec.LookPath(override); err == nil {
				return claudeRunner{executable: executable}, nil
			}
		}
		return claudeRunner{}, ErrClaudeUnavailable
	}
	if executable, err := exec.LookPath("claude"); err == nil {
		return claudeRunner{executable: executable}, nil
	}
	candidates := []string{"/opt/homebrew/bin/claude", "/usr/local/bin/claude"}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".local/bin/claude"))
	}
	for _, candidate := range candidates {
		if executable, err := exec.LookPath(candidate); err == nil {
			return claudeRunner{executable: executable}, nil
		}
	}
	return claudeRunner{}, ErrClaudeUnavailable
}

func claudeSkills(files []string) []Skill {
	var skills []Skill
	for _, file := range files {
		entry, found := strings.CutPrefix(file, claudeSkillDirectory+"/")
		if !found {
			continue
		}
		name, found := strings.CutSuffix(entry, "/SKILL.md")
		if found && claudeSkillName.MatchString(name) {
			skills = append(skills, Skill{ID: name, Name: name})
		}
	}
	return skills
}

func (runner claudeRunner) command(ctx context.Context, directory string, args ...string) (*exec.Cmd, bool) {
	if runner.execution.Primary.Model != "" {
		args = append(args, "--model", runner.execution.Primary.Model)
	}
	if runner.execution.Primary.Effort != "" {
		args = append(args, "--effort", runner.execution.Primary.Effort)
	}
	cmd := localCommand(ctx, runner.executable, args...)
	cmd.Dir = directory
	env, bedrock := claudeBedrockEnvironment(cmd.Environ())
	cmd.Env = append(env, "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1")
	if runner.execution.Subagents.Model != "" {
		// Make the selected default apply to built-in Explore and Plan as well.
		cmd.Env = append(cmd.Env,
			"CLAUDE_CODE_SUBAGENT_MODEL="+runner.execution.Subagents.Model,
			"CLAUDE_CODE_SUBAGENT_MODEL_FORCE=1")
	}
	if runner.execution.Subagents.Effort != "" {
		cmd.Env = append(cmd.Env, "CLAUDE_CODE_SUBAGENT_EFFORT="+runner.execution.Subagents.Effort)
	}
	return cmd, bedrock
}

func (runner claudeRunner) Run(ctx context.Context, directory, prompt string, emit func(ActivityUpdate)) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, taskRuntime)
	defer cancel()
	scratch, err := os.MkdirTemp(filepath.Dir(directory), "claude-temp-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(scratch)
	goCache := filepath.Join(scratch, "go-build")
	if err := os.Mkdir(goCache, 0700); err != nil {
		return "", err
	}
	settings, err := runner.settings(directory, scratch)
	if err != nil {
		return "", err
	}
	args := []string{
		"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages", "--no-session-persistence",
		"--restricted", "--permission-mode", "dontAsk", "--strict-mcp-config",
		"--settings", settings,
		"--tools", "Read,Glob,Grep,Edit,Write,Bash,Agent,TaskOutput,TaskStop",
	}
	mcpConfig := `{"mcpServers":{}}`
	allowedTools := "Edit(./**),Write(./**),Agent"
	var routingPrompt string
	if runner.execution.Automatic && runner.router != nil {
		model, url, closeRouter := prepareModelRouting(ctx, runner.router(), prompt, emit)
		defer closeRouter()
		runner.execution.Primary = model
		if url != "" {
			encoded, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{routingServerName: map[string]string{"type": "http", "url": url}}})
			mcpConfig = string(encoded)
			allowedTools += "," + routingTool
			args = append(args, "--append-system-prompt", routingInstructions)
			routingPrompt = "\n" + routingInstructions
		}
	}
	args = append(args, "--mcp-config", mcpConfig, "--allowedTools", allowedTools)
	if routingPrompt == "" {
		args = append(args, "--disallowedTools", "mcp__*")
	}
	cmd, bedrock := runner.command(ctx, directory, args...)
	cmd.Env = append(cmd.Env, "TMPDIR="+scratch, "GOCACHE="+goCache)
	if routingPrompt != "" {
		// A fork inherits its parent's model regardless of the routing decision.
		cmd.Env = append(cmd.Env, "CLAUDE_CODE_FORK_SUBAGENT=0", "CLAUDE_CODE_SUBAGENT_MODEL_FORCE=0")
	}
	instructions := taskInstructionsFor(runner.kind) + " Follow relevant project guidance in CLAUDE.md or AGENTS.md if present."
	if runner.kind.IsDevelopment() {
		instructions += " Give a brief user-facing update before the first tool call and when moving between investigation, implementation, and verification."
	} else {
		instructions += " Give a brief user-facing update before the first tool call and when moving between major stages of the task."
	}
	if runner.skillPath != "" {
		instructions += "\nRead and follow " + runner.skillPath + " in this worktree to complete the objective."
	}
	cmd.Stdin = strings.NewReader(instructions + routingPrompt + "\n\nObjective:\n" + prompt)
	stderr := &testOutput{}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		_ = stdout.Close()
		return "", runnerFailure("Claude Code could not start. Check the CLI executable and try again.")
	}
	stream, readErr := readClaude(stdout, directory, emit)
	if readErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", runnerFailure("Claude Code reached the run time limit.")
	}
	if readErr != nil || waitErr != nil || !stream.completed {
		return "", claudeError(stream.diagnostic+"\n"+stderr.buffer.String(), bedrock, "Claude Code encountered an error. Review the diff for changes made so far.")
	}
	if stream.finalMessage == "" {
		if !runner.kind.IsDevelopment() {
			return "Claude Code finished. Review the task result.", nil
		}
		return "Claude Code finished. Review the diff and test results.", nil
	}
	return stream.finalMessage, nil
}

func (runner claudeRunner) settings(directory, scratch string) (string, error) {
	// This worktree shares Git metadata with the original checkout. Only Trama writes it.
	settings, err := json.Marshal(map[string]any{
		"disableAllHooks": true,
		"sandbox": map[string]any{
			"enabled":                  true,
			"failIfUnavailable":        true,
			"allowUnsandboxedCommands": false,
			"autoAllowBashIfSandboxed": true,
			"filesystem": map[string][]string{
				"allowWrite": {scratch},
				"denyWrite":  {runner.gitDirectory, filepath.Join(directory, ".git")},
			},
			"network": map[string]bool{"strictAllowlist": true, "allowLocalBinding": false, "allowAllUnixSockets": false},
		},
		"permissions": map[string][]string{"deny": {"Edit(./.git)", "Write(./.git)"}},
	})
	return string(settings), err
}

func claudeError(diagnostic string, bedrock bool, fallback runnerFailure) error {
	message := strings.ToLower(diagnostic)
	authError := strings.Contains(message, "not logged in") || strings.Contains(message, "invalid api key") ||
		strings.Contains(message, "unauthorized") || strings.Contains(message, "authentication_failed") ||
		strings.Contains(message, "401")
	if bedrock {
		const credentialsError runnerFailure = "Claude Code could not authenticate to Amazon Bedrock. Check the configured AWS credentials. For an SSO profile, run `aws sso login --profile <profile>`."
		switch {
		case strings.Contains(message, "credential"), strings.Contains(message, "expiredtoken"),
			strings.Contains(message, "expired token"), strings.Contains(message, "security token"),
			strings.Contains(message, "sso token"), strings.Contains(message, "unrecognizedclient"),
			strings.Contains(message, "invalidsignature"):
			return credentialsError
		case strings.Contains(message, "accessdenied"), strings.Contains(message, "access denied"),
			strings.Contains(message, "not authorized to perform"), strings.Contains(message, "403"):
			return runnerFailure("Amazon Bedrock denied access. Check the AWS role's permissions, region and model access.")
		case authError:
			return credentialsError
		}
	}
	switch {
	case authError:
		return runnerFailure("Sign in by running `claude auth login`, then try again.")
	case strings.Contains(message, "rate limit"), strings.Contains(message, "rate_limit"), strings.Contains(message, "usage limit"), strings.Contains(message, "429"):
		return runnerFailure("Claude Code reached a usage limit. Try again when usage is available.")
	case strings.Contains(message, "unknown option"), strings.Contains(message, "unrecognized option"):
		return runnerFailure("This version of Claude Code does not support Trama's options. Update the CLI and try again.")
	case strings.Contains(message, "sandbox"):
		return runnerFailure("Claude Code could not run with the required sandbox. Check the CLI installation and try again.")
	case strings.Contains(message, "connect"), strings.Contains(message, "network"):
		return runnerFailure("Claude Code could not connect. Check your network connection and try again.")
	default:
		return fallback
	}
}
