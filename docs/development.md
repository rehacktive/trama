# Development and configuration

## Build and run

Use macOS 14 or later with the Apple command-line tools, Swift 5.9 or later, Git, and Go 1.25 or later. Run the build script from the repository root. It assembles `Trama.app` for your machine's architecture.

```sh
./scripts/build-app.sh
open build/Trama.app
```

Choose **Open Project** to load a local Git repository. [Using Trama](using-trama.md#open-a-project)

### SwiftUI macro plugin not found

If a build with the Apple command-line tools fails with `plugin for module 'SwiftUIMacros' not found`, try Swift 6.3.3 with the macOS 26.5 SDK. This combination has been verified without the full Xcode app.

Install the [Swift 6.3.3 toolchain](https://www.swift.org/install/macos/) and check that the macOS 26.5 SDK is available with `xcrun --sdk macosx26.5 --show-sdk-path`. Then select the toolchain and SDK in the current shell before building:

```sh
export PATH="/Library/Developer/Toolchains/swift-6.3.3-RELEASE.xctoolchain/usr/bin:$PATH"
export SDKROOT="$(xcrun --sdk macosx26.5 --show-sdk-path)"
swift --version
./scripts/build-app.sh
```

If the toolchain was installed under `~/Library/Developer/Toolchains` instead, adjust the `PATH` accordingly. These environment changes apply only to the current shell. Installing a different Swift toolchain does not install the macOS SDK.

## Codex setup

Trama uses the installed Codex CLI, including the version distributed with the ChatGPT app for macOS. Run `codex login` if the CLI needs you to sign in. Set `TRAMA_CODEX_PATH` to an absolute executable path to choose a different installation. Trama runs Codex in `workspace-write` mode and disables network access and interactive approvals for agent commands. [Codex non-interactive mode](https://learn.chatgpt.com/docs/non-interactive-mode) · [Codex sandbox configuration](https://learn.chatgpt.com/docs/config-file/config-reference)

## Claude Code setup

Install a current Claude Code CLI that supports `--restricted`, then select **Claude Code** in **New task**. For Anthropic sign-in, run `claude auth login`. Trama looks for `claude` on `PATH` and in common install locations, including `~/.local/bin/claude`. Set `TRAMA_CLAUDE_PATH` to an absolute executable path to choose a different installation. [Claude Code CLI reference](https://code.claude.com/docs/en/cli-reference)

Trama runs Claude Code in restricted print mode with structured activity events and a Bash sandbox. The session denies interactive approval requests and requires the sandbox to be available. It uses the worktree and a temporary directory for task edits and protects the repository’s shared Git metadata. The CLI uses local credentials and retains any applicable organization policy. [Headless mode](https://code.claude.com/docs/en/headless) · [Bash sandboxing](https://code.claude.com/docs/en/sandbox-reference)

Both agent runners set `TMPDIR` and zsh's `TMPPREFIX` inside the task's private writable temporary directory. Shell heredocs and process substitutions can then create their temporary files within the sandbox. Configure writable build caches under `$TMPDIR` if a development tool needs them, for example `GOCACHE="$TMPDIR/go-cache" go test ./...`.

### Amazon Bedrock

Trama reads the Bedrock configuration saved by the Claude Code setup wizard in `~/.claude/settings.json` or `$CLAUDE_CONFIG_DIR/settings.json`. This works when Trama opens from Finder. For a configuration set only through shell exports, save the Bedrock variables in the user settings file or launch the Trama executable from that shell. Values passed to Trama in its environment take precedence. [Claude Code on Amazon Bedrock](https://code.claude.com/docs/en/amazon-bedrock)

For example, merge these fields into your user settings for an existing AWS profile. Use the profile and region configured on your machine.

```json
{
  "env": {
    "CLAUDE_CODE_USE_BEDROCK": "1",
    "AWS_PROFILE": "bedrock",
    "AWS_REGION": "eu-west-1"
  }
}
```

For an expired AWS SSO session, run `aws sso login --profile bedrock` with your profile name and retry the task. This also applies if your interactive Claude setup normally refreshes the session with `awsAuthRefresh`. [AWS SSO setup](https://code.claude.com/docs/en/amazon-bedrock)

## Local data

Trama stores project analysis and task history outside the repository at `~/Library/Application Support/Trama/Projects/<project-id>/`. Saved tasks include the objective, summary, affected files, review feedback, commit when available, and the latest test result and log. Open tasks also retain the latest reviewed diff and comment drafts. The project's `Worktrees/` folder holds open task checkouts until they are accepted or discarded. Set `TRAMA_DATA_DIR` to use a different data directory during development.

Each project's `Verification.json` stores its ordered verification commands and automatic settings. Task archives hold the latest result and bounded log for each check and reviewed revision.

## Run the Go tests

```sh
cd core
go test ./...
```

[Back to Trama](../README.md)
