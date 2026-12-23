package goal

import (
	"fmt"
	"path/filepath"
	"strings"
)

func (event codexEvent) commandActivity(state string) ActivityUpdate {
	kind, label := commandLabel(event.Item.Command)
	update := ActivityUpdate{Kind: kind, Message: label, State: state, ExitCode: event.Item.ExitCode, itemID: event.Item.ID}
	if state == "failed" {
		update.Detail = commandDiagnostic(event.Item.Output, event.Item.ExitCode)
		update.Command = displayText(event.Item.Command, 8192)
		update.Output = failureOutput(event.Item.Output)
	}
	return update
}

// Keep both ends of lengthy output, where the failing command and final error
// are often reported, while bounding the size of the task archive.
func failureOutput(output string) string {
	const limit = 16 * 1024
	text := []rune(displayText(output, len(output)))
	if len(text) <= limit {
		return string(text)
	}
	return string(text[:limit/2]) + "\n… output truncated …\n" + string(text[len(text)-limit/2:])
}

// Match simple invocations. Shell expressions can do more than their first executable suggests.
func commandLabel(command string) (kind, label string) {
	if strings.TrimSpace(command) == "" {
		return "command", ""
	}
	words := commandWords(command)
	if len(words) == 0 {
		return "command", "Shell command"
	}
	name := filepath.Base(words[0])
	var subcommand string
	if len(words) > 1 {
		subcommand = words[1]
	}
	switch name {
	case "go":
		switch subcommand {
		case "test":
			for _, flag := range words[2:] {
				if key, _, _ := strings.Cut(flag, "="); key == "-cover" || key == "-coverprofile" || key == "-coverpkg" {
					return "check", "Go test coverage"
				}
			}
			return "check", "Go tests"
		case "vet":
			return "check", "Go static analysis"
		case "build":
			return "check", "Go build"
		}
	case "swift", "cargo":
		language := "Swift"
		if name == "cargo" {
			language = "Rust"
		}
		if subcommand == "test" {
			return "check", language + " tests"
		}
		if subcommand == "build" {
			return "check", language + " build"
		}
	case "npm", "pnpm", "yarn":
		if subcommand == "test" || (len(words) > 2 && subcommand == "run" && words[2] == "test") {
			return "check", "Tests with " + name
		}
	case "pytest":
		return "check", "Python tests"
	case "python", "python3":
		if len(words) > 2 && subcommand == "-m" && (words[2] == "pytest" || words[2] == "unittest") {
			return "check", "Python tests"
		}
	case "git":
		switch subcommand {
		case "status":
			return "command", "Check Git status"
		case "diff":
			return "command", "Read Git diff"
		case "log":
			return "command", "Read Git history"
		}
	case "rg", "grep":
		return "command", "Search the project"
	case "cat", "head", "tail":
		return "command", "Read files"
	case "ls", "pwd":
		return "command", "Browse directories"
	}
	return "command", "Shell command"
}

func commandWords(command string) []string {
	command = strings.TrimSpace(command)
	words := strings.Fields(command)
	if len(words) >= 3 {
		switch filepath.Base(words[0]) {
		case "sh", "bash", "zsh":
			if words[1] == "-c" || words[1] == "-lc" {
				args := strings.TrimSpace(command[len(words[0]):])
				script := strings.TrimSpace(args[len(words[1]):])
				if len(script) < 2 || (script[0] != '\'' && script[0] != '"') || script[0] != script[len(script)-1] {
					return nil
				}
				command = script[1 : len(script)-1]
			}
		}
	}
	if strings.ContainsAny(command, "&;|<>`$\\\n\r()") {
		return nil
	}
	words = strings.Fields(command)
	for len(words) > 0 {
		name, _, found := strings.Cut(words[0], "=")
		if !found || !environmentName(name) {
			break
		}
		words = words[1:]
	}
	return words
}

func environmentName(name string) bool {
	if name == "" {
		return false
	}
	for i, char := range name {
		if char == '_' || (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z') || (i > 0 && char >= '0' && char <= '9') {
			continue
		}
		return false
	}
	return true
}

func commandDiagnostic(output string, code *int) string {
	text := strings.ToLower(output)
	switch {
	case (code != nil && *code == 127) || strings.Contains(text, "command not found"):
		return "Command not found."
	case strings.Contains(text, "command denied by sandbox"):
		return "The task sandbox denied the command. Check its filesystem or network access."
	case strings.Contains(text, "permission denied"), strings.Contains(text, "operation not permitted"):
		return "Permission denied while running the command."
	case strings.Contains(text, "no such file or directory"):
		return "The command requires a file or directory that does not exist."
	default:
		return ""
	}
}

func (event codexEvent) emitFileActivity(roots []string, emit func(ActivityUpdate)) {
	changes := event.Item.Changes
	if len(changes) == 0 {
		return
	}
	names := make([]string, 0, min(len(changes), 3))
	for _, change := range changes {
		if path := projectRelativePath(change.Path, roots); path != "" {
			names = append(names, path)
			if len(names) == 3 {
				break
			}
		}
	}
	if len(changes) == 1 {
		title := "File updated"
		switch changes[0].Kind {
		case "add":
			title = "File added"
		case "delete":
			title = "File deleted"
		}
		if len(names) == 1 {
			title += ": " + names[0]
		}
		emit(ActivityUpdate{Kind: "file", Message: title})
		return
	}
	detail := strings.Join(names, " · ")
	if detail != "" && len(names) < len(changes) {
		detail += " · …"
	}
	emit(ActivityUpdate{Kind: "file", Message: fmt.Sprintf("%d files updated", len(changes)), Detail: detail})
}

func projectRelativePath(path string, roots []string) string {
	if filepath.IsAbs(path) {
		for _, root := range roots {
			if root == "" {
				continue
			}
			relative, err := filepath.Rel(root, path)
			if err == nil && filepath.IsLocal(relative) && relative != "." {
				return displayText(relative, 160)
			}
		}
		return ""
	}
	if !filepath.IsLocal(path) || filepath.Clean(path) == "." {
		return ""
	}
	return displayText(filepath.Clean(path), 160)
}
