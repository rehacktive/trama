# Architecture and local API

## Project structure

| Path | Responsibility |
| --- | --- |
| `core/cmd/tramad` | Daemon startup, handshake, and loopback HTTP listener |
| `core/internal/api` | JSON API and per-launch authentication |
| `core/internal/repository` | Project files, worktrees, diffs, and Git integration |
| `core/internal/analysis` | Generating and loading the project analysis Markdown |
| `core/internal/goal` | Task lifecycle, Codex, Claude Code and Demo adapters, history, and verification |
| `macos/Sources/Trama` | SwiftUI app, file editor, daemon management, and HTTP client |

## Daemon and API

The app starts `tramad` and sends a per-launch random token over a pipe. The daemon listens on an ephemeral port at `127.0.0.1` and reports the port on stdout. The app uses the token to authenticate local HTTP requests.

| Operation | Endpoint |
| --- | --- |
| Open a repository | `POST /v1/projects/open` |
| Create a Git project in an empty folder | `POST /v1/projects/create` |
| Initialize Git in an existing project folder | `POST /v1/projects/initialize` |
| Read a project snapshot | `GET /v1/projects/{id}` |
| Materialize approved report items | `POST /v1/projects/{id}/tasks/{task}/follow-ups` |
| Edit, discard, or restore a planned task | `PUT` or `DELETE /v1/projects/{id}/tasks/{task}/draft`, or `POST /v1/projects/{id}/tasks/{task}/draft/restore` |
| Regenerate the project analysis | `POST /v1/projects/{id}/analysis` |
| Read or save a project file | `GET` or `PUT /v1/projects/{id}/files?path=…` |
| List available agents and project skill options | `GET /v1/agents?projectId=<id>` |
| Start a task | `POST /v1/goals` |
| Read supervisor chat and progress, or submit a turn | `GET` or `POST /v1/projects/{id}/supervisor` |
| Inspect the proposal | `GET /v1/goals/{id}/diff` |
| Compare two reviewed revisions | `GET /v1/goals/{id}/comparison?from=…&revision=…` |
| Continue the task or build a local preview | POST /v1/goals/{id}/revise with revision and feedback, or POST /v1/goals/{id}/preview with revision |
| Stop a running preview | `DELETE /v1/goals/{id}/preview` |
| Stop, restart, test, accept, or discard a task | `POST /v1/goals/{id}/cancel`, `/restart`, `/verify`, `/accept`, or `/discard` |
| Read or save a project's verification profile | `GET` or `PUT /v1/projects/{id}/verification-profile` |
| Read or save a legacy project execution profile | `GET` or `PUT /v1/projects/{id}/execution-profile` |
| Read model routing status or update the TypeSafe key and routing profile | `GET` or `PUT /v1/model-routing` |
| Run all configured checks or one check | `POST /v1/goals/{id}/verify-profile` with `revision` and an optional `checkId` |
| Save or remove a review comment | `PUT` or `DELETE /v1/goals/{id}/comments/{comment}` |
| Inspect a proposal branch | `GET /v1/projects/{id}/proposals/{proposal}/diff` |
| Merge or restore a proposal branch | `POST /v1/projects/{id}/proposals/{proposal}/merge` or `/restore` |
| Prepare or create a pull request | `GET` or `POST /v1/projects/{id}/proposals/{proposal}/pull-request` |

Project snapshots list tracked regular files and untracked regular files that Git does not ignore. A file `PUT` requires the version read from disk and returns `409` if the content changed. For project skill options, read the selected agent's `skills` list. Include its `skillId` in `POST /v1/goals` to select a skill explicitly. The task response and history carry that ID when a skill was selected in Trama.

Opening a folder without a Git repository returns `422` with the error code `repository_missing`. Accepting the initialization offer calls `POST /v1/projects/initialize` with the same absolute `path`. Trama initializes the repository and returns the standard project snapshot, with the original files available for the first commit.

Task and brainstorm requests accept a `kind` of `development`, `analysis`, `review` or `planning`. Omitted kinds and older archives use `development`. A report task may be followed by a new task whose start request specifies the approved task's `sourceTaskId`.

Project snapshots and task reviews include `localCommands` with detected setup, run, URL and test instructions. A task's commands are detected from its reviewed Git tree. A web preview runs in an exported copy of that revision, with a managed process and a loopback HTTP address. A preview request can also include a custom `command` and `url` for a foreground local server.

## Task lifecycle

The Go service supports concurrent tasks in a repository. Each task has its own detached worktree at the target branch's current commit, agent process and review state. Project snapshots list tasks by ID. The daemon collects normalized activity events while the agent runs and archives them with the task. The proposal diff comes from the worktree relative to its base. A task enters review with an outcome of `completed`, `interrupted`, or `failed`, with any partial changes available in the diff. Restarting a task in review starts a new invocation of the same agent in its existing worktree, preserving partial changes, clarification answers, feedback and activity. Profile check results retain their original revision, while the custom test and preview are reset. [Git worktree](https://git-scm.com/docs/git-worktree)

Open tasks use worktrees in Trama's project data folder. During shutdown, the service stops agent processes and previews and keeps their worktrees and archives. Opening a project validates each saved worktree registration and reconstructs its latest review, including comments and test results. Interrupted runs wait for an explicit restart. An exclusive file lock prevents a second daemon from attaching while a worktree is still in use. If a checkout is missing, its last saved diff and history remain available.

Development reviews keep an ordered sequence of tree snapshots. Internal Git refs keep each reviewed tree reachable across further agent runs, restarts and Git garbage collection. The comparison endpoint diffs a previous snapshot against the currently reviewed tree. Comment anchors, verification and acceptance continue to use the current proposal's original-base diff. Discarding a task removes its snapshot refs.

Accepting a proposal reconstructs the reviewed tree and atomically creates a local branch and a Git ref to the exact commit. Merging is a separate operation. Tests compare the proposal branch with the reviewed tree, check that acceptance preserves `HEAD` and the checked-out files, and cover sequential proposals and merge conflicts. Verification results are tied to the tree that was tested. Any change to the diff invalidates that result. [Git update-ref](https://git-scm.com/docs/git-update-ref)

For Analysis, Review and Planning, the agent writes a JSON artifact with Markdown and structured follow-up items to its private worktree. Trama validates the artifact from the reviewed Git tree and exposes it in the diff response and task detail. The accept endpoint requires the exact reviewed revision and archives the result before removing the worktree. Additional changes prevent approval. Report approval does not create a branch, and development verification and preview endpoints are unavailable for these tasks.

Approved report archives are the source of truth for the project document library. Trama materializes their Markdown in the project's data directory under `Documents` and reconstructs a missing file from the saved result. Follow-up creation uses stable per-report item IDs, making retries idempotent. Planned tasks persist in the existing task archive with their source item, editable objective, agent configuration and prerequisite IDs. Starting a draft using `draftId` in the start request preserves its ID. Prerequisite development proposals must be merged and included in the exact starting commit; prerequisite document tasks must be approved. The plan can be prepared and persisted before any agent is started.

Verification profiles are stored per project. The background runner executes an ordered snapshot of the saved commands in the reviewed worktree. It archives the latest result for each check and revision and checks the tree before and after each command. A changed tree interrupts the remaining checks and keeps the original revision on the recorded results. The task archive also records revisions for which automatic verification has been scheduled, preventing duplicate runs after reopening or a crash.

New tasks use an automatic execution setting. The daemon snapshots the current TypeSafe key and routing profile per run. It calls Jev with the immediate assignment and its task context, using a `choice` question for complexity and `noul` questions for criticality and visual requirements. Trama maps those probabilities to model families using Economy, Balanced or Quality. The initial complexity thresholds for selecting advanced models are 85%, 65% and 35% respectively. Economy and Balanced select fast models when the simple class reaches 50% or 70%; Quality uses a balanced model for simple assignments. Criticality at 70% selects the strongest available model in every profile, and visual requirements at 70% select the available visual model when the criticality threshold is unmet.

The Codex catalog resolves each family to its preferred visible and API-supported model. Claude uses the native Haiku, Sonnet and Opus aliases. A missing key uses CLI defaults; an unavailable or invalid Jev result uses the profile's balanced or advanced fallback when available. The routing profile is stored in `ModelRouting.json` in the daemon's data directory. The key is persisted by the macOS app in Keychain and held in daemon memory. It is omitted from task archives, API responses, routing preferences and child-process environments.

For native subagents, the daemon exposes a per-run loopback MCP endpoint containing only the model-selection tool. The CLI receives an instruction to ask for a decision with each delegated prompt and use the returned model for that spawn. No project configuration files are modified. The endpoint closes at the end of the run. The native CLI controls subagent creation, so selection is advisory if an agent bypasses the tool or the CLI overrides its model. Activity records the routing decision, confidence and CLI-reported model. Restarts and feedback rerun automatic selection, while archived legacy settings remain readable and legacy API clients can replay their saved execution configuration. [TypeSafe API](https://api.typesafe.ai/docs)


## Project supervisor

The supervisor is a conversational coordinator running through a tool-free structured CLI invocation. Every turn receives recent conversation, the current project metadata, available workers and recorded task states. The optional Jev router selects the model for the supervisor's reply. The result contains a response and a bounded set of typed actions to start a new or planned task, request a revision, stop, or restart a worker. The daemon validates task IDs against the project and dispatches through the existing goal service. The supervisor uses the normal review and worktree lifecycle.

A project stores its conversation in `Supervisor.json` alongside task archives. Submission records a request ID and the pending user message before starting an asynchronous supervisor turn. Repeated request IDs return the existing conversation. A previous daemon's pending turn is recorded as interrupted during recovery. The progress feed derives stable milestones from task activity, including subagent starts and finishes and verification results. The macOS workspace polls supervisor state while the project is open and keeps its existing task monitors active, so conversation and progress continue while other project pages are displayed.

## Adapter behavior and future work

Sandbox rules, launch from Finder, and child process termination are part of the adapter contract. Codex and Claude Code stream JSON activity records into the same task history. Trama computes the reviewed changes from Git for both runners. Signed distribution is planned. [Codex CLI](https://learn.chatgpt.com/docs/non-interactive-mode) · [Claude Code headless mode](https://code.claude.com/docs/en/headless) · [Claude Code permissions](https://code.claude.com/docs/en/permissions)

A future SQLite and SSE implementation could persist activity before publishing it and use a monotonic cursor for resuming the stream.

[Back to Trama](../README.md)
