package goal

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
)

const taskRuntime = 15 * time.Minute

const taskInstructions = "Work in this worktree. Leave the changes uncommitted for review and do not push. Write progress updates and the final summary in English. Summarize what changed, why the implementation works, and the tests you actually ran. For runnable projects, explain the exact setup and start commands, the local URL if applicable, and how to exercise the implemented feature. Document changed startup instructions in the project README. When implementing a local web server, make its loopback address or port configurable."
const taskTemporaryFiles = " Use the task's TMPDIR for temporary files and writable build caches. Prefer native file-editing tools to large shell commands when editing files."

func taskInstructionsFor(kind TaskKind) string {
	if kind.IsDevelopment() {
		return taskInstructions + taskTemporaryFiles
	}
	return "Work in this worktree. Follow the task type and result artifact instructions. Preserve the project's tracked files and do not commit or push. Write progress updates and a brief final summary in English. Provide the full deliverable in the required result artifact." + taskTemporaryFiles
}

type runnerFailure string

func (failure runnerFailure) Error() string { return string(failure) }

type worktreeLeaseKey struct{}

func localCommand(ctx context.Context, executable string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, "TYPESAFE_API_KEY=")
	})
	if lease, ok := ctx.Value(worktreeLeaseKey{}).(*os.File); ok && lease != nil {
		// If the daemon crashes, a surviving CLI keeps the worktree locked.
		cmd.ExtraFiles = append(cmd.ExtraFiles, lease)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// Drain oversized records without keeping their contents or losing later events.
func readJSONLines(input io.Reader, limit int, consume func([]byte)) error {
	reader := bufio.NewReaderSize(input, limit)
	skipping := false
	for {
		line, err := reader.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			skipping = true
			continue
		}
		if !skipping && len(line) > 0 {
			consume(line)
		}
		skipping = false
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
