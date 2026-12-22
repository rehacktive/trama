package goal

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestClaudeRunUsesTemporaryGoCache(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "success"
		if fail {
			name = "failure"
		}
		t.Run(name, func(t *testing.T) {
			testClaudeGoCache(t, fail)
		})
	}
}

func testClaudeGoCache(t *testing.T, fail bool) {
	t.Helper()
	root := t.TempDir()
	worktree := filepath.Join(root, "checkout")
	if err := os.Mkdir(worktree, 0700); err != nil {
		t.Fatal(err)
	}
	cacheRecord := filepath.Join(root, "cache-path")
	settingsRecord := filepath.Join(root, "settings.json")
	cli := filepath.Join(root, "claude")
	script := `#!/bin/sh
set -eu
test "$GOCACHE" = "$TMPDIR/go-build"
test -d "$GOCACHE"
printf '%s' "$GOCACHE" > "$TRAMA_TEST_CACHE_RECORD"
while [ "$#" -gt 0 ]; do
	if [ "$1" = "--settings" ]; then
		printf '%s' "$2" > "$TRAMA_TEST_SETTINGS_RECORD"
		break
	fi
	shift
done
if [ "$TRAMA_TEST_FAIL" = 1 ]; then
	exit 1
fi
printf 'package main\nfunc main() {}\n' > "$TMPDIR/main.go"
GOWORK=off GOPROXY=off go build -o "$TMPDIR/program" "$TMPDIR/main.go"
printf '%s\n' '{"type":"result","subtype":"success","result":"Built."}'
`
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRAMA_TEST_CACHE_RECORD", cacheRecord)
	t.Setenv("TRAMA_TEST_SETTINGS_RECORD", settingsRecord)
	t.Setenv("TRAMA_TEST_FAIL", "0")
	if fail {
		t.Setenv("TRAMA_TEST_FAIL", "1")
	}
	t.Setenv("GOCACHE", filepath.Join(root, "inherited-cache"))
	runner := claudeRunner{executable: cli, gitDirectory: filepath.Join(root, ".git")}
	summary, err := runner.Run(context.Background(), worktree, "Build", func(ActivityUpdate) {})
	if fail && err == nil || !fail && (err != nil || summary != "Built.") {
		t.Fatalf("Claude run failed: summary %q, error %v", summary, err)
	}
	cache, err := os.ReadFile(cacheRecord)
	if err != nil {
		t.Fatal(err)
	}
	cachePath := string(cache)
	if !filepath.IsAbs(cachePath) || filepath.Base(cachePath) != "go-build" ||
		!strings.HasPrefix(filepath.Base(filepath.Dir(cachePath)), "claude-temp-") {
		t.Fatalf("unexpected cache path %q", cachePath)
	}
	settingsJSON, err := os.ReadFile(settingsRecord)
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Sandbox struct {
			Enabled                  bool `json:"enabled"`
			FailIfUnavailable        bool `json:"failIfUnavailable"`
			AllowUnsandboxedCommands bool `json:"allowUnsandboxedCommands"`
			Filesystem               struct {
				AllowWrite []string `json:"allowWrite"`
				DenyWrite  []string `json:"denyWrite"`
			} `json:"filesystem"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(settingsJSON, &settings); err != nil {
		t.Fatal(err)
	}
	sandbox := settings.Sandbox
	if !sandbox.Enabled || !sandbox.FailIfUnavailable || sandbox.AllowUnsandboxedCommands ||
		!slices.Equal(sandbox.Filesystem.AllowWrite, []string{filepath.Dir(cachePath)}) ||
		!slices.Contains(sandbox.Filesystem.DenyWrite, runner.gitDirectory) ||
		!slices.Contains(sandbox.Filesystem.DenyWrite, filepath.Join(worktree, ".git")) {
		t.Fatalf("unexpected sandbox settings: %+v", sandbox)
	}
	if _, err := os.Stat(cachePath); !os.IsNotExist(err) {
		t.Fatalf("temporary cache was not removed: %v", err)
	}
}
