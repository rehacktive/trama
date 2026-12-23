# Using Trama

Choose **View → Theme → Light** or **Black** to change the app and editor together. Trama starts in Black and remembers your choice across launches.

## Open a project

Choose **Open Project** (⌘O) and select a folder inside a local Git repository. The project opens in **Supervisor**. **Overview** shows the project analysis and recent tasks. On the first open, Trama writes an `Analysis.md` with the README overview, repository structure, likely entry points, toolchains, build and CI files, and detected tests. Subsequent visits load that report. Use **Regenerate** to update it from the current working tree or **Show Markdown** to reveal the file in Finder.

If the selected folder has no Git repository, Trama offers **Initialize Git repository**. Choose it to run `git init` in the selected folder and open the project. Its existing files are available in **Local Changes**, where you can stage them and create the first commit.

**Run and test locally** shows the currently detected setup, startup command, local URL and test command. Trama checks the current project on refresh, including after merging changes. Regenerating the Markdown also documents these commands in `Analysis.md`.

To start a project from scratch, choose **New Project** (⌘N) and select or create an empty folder. Trama runs `git init` and creates an empty initial commit using your Git identity so you can start a task immediately. If Git cannot create the commit, configure your Git name and email and use **Local Changes** to create the first commit.

## Work with the supervisor

Open **Supervisor** to talk to a project-level agent. Choose Codex or Claude Code in the header, then describe what you need in the message field. The supervisor can clarify requirements, start one or more independent tasks, start a planned task, and answer questions about current progress. For example, ask it to investigate a bug, implement a fix, or explain which reviewers are still running. If Jev is configured, it selects a model for the supervisor's reply and for delegated work.

The conversation remains available while workers run. The supervisor reports task assignments, agent messages, subagent starts and results, model choices, verification, errors and proposals ready for review as Trama records them. Expand a task's grouped updates to inspect its activity, or use the project activity inspector to open a running task, a proposal in review, a branch awaiting merge or a planned task. Toggle the inspector using the button in the Supervisor header. The Supervisor entry shows unread updates while you are on another project page.

Messages support Markdown, including code blocks and tables. Type `@` and search for a project file, then choose a result with the arrow keys and Enter or click it. The message includes the project-relative path, and the conversation links to the file editor. Use the paperclip to attach up to four UTF-8 text files (16 KiB total). Their contents are sent to the supervisor and saved with the message. Press **⌘K** anywhere in the project window to search for tasks, project files and actions.

Ask the supervisor to stop or restart a specific task, or request a revision after its worker has finished. Feedback on a running worker can be applied when it reaches review. The supervisor launches work through the normal isolated worktrees, task prerequisites and review workflow. Accept or merge proposals in the task review and repository views.

User and supervisor messages are saved locally for each project. Recent progress is reconstructed from the existing task activity when you reopen the project. If a supervisor response was interrupted by quitting, the conversation retains the request and its existing tasks, and lets you continue without automatically starting duplicate work.

## Start and review a task

1. Check out a branch with at least one commit and a clean working tree. Open **New task**, select **Development**, choose **Codex** or **Claude Code**, enter the change you want, and click **Start task**. Choose **Demo** to try the review workflow with a local demo task. [Codex setup](development.md#codex-setup) · [Claude Code setup](development.md#claude-code-setup)
2. Follow messages, file changes, checks, and errors in **Activity**. Expand a command group to inspect the individual entries. For a failed command, open **Error details** to inspect the command and its output. These details are saved in the local task history. Use **Stop** to interrupt the task and review the changes made so far. Use **Restart** to continue the objective in the same worktree, including the previous review feedback.
3. Inspect **Diff** and use **Tests** to run the project's verification profile or an individual check in the task checkout. You can also run a custom command. Results include status, duration and logs, and remain tied to the revision tested.
4. In **Diff**, use the comment button next to a line or block to save a draft. In **Comments**, review, edit, or remove your drafts. Choose **Request changes** to send them with any general feedback and continue with the same agent in the same checkout. In the next review, mark each addressed comment as resolved. Review history keeps the feedback you sent. Run tests again after each revision.
   In a Development review, **Compare with** lets you select the original base or a previous revision. **Previous revision** jumps directly to the last reviewed proposal. The comparison shows changes between the selected trees, including files restored to their original content. Choose **Base** to annotate the current proposal. Existing comments retain their original revision, and snapshots are available after reopening the project.
5. In **Preview**, choose **Prepare preview**, then **Launch app** or **Open in browser**. Trama detects the recipe from the reviewed revision and prepares it in a fresh copy of those files. For other web servers, enter a **Custom server command** and its local HTTP URL. Use **Stop preview** to shut down a running web preview. Only run trusted projects because the displayed command can execute project code.
6. Use **Open worktree** to inspect the proposed files in Finder while the task is running or in review. Choose **Accept to branch** to commit the reviewed changes onto a local `trama/<id>` branch using your Git name and email. Then use **Repository → Branches → Merge** to apply the files to the project folder. Choose **Discard proposal** to remove the temporary checkout and its changes. Accepting or discarding deletes the preview, as do rebuilding, requesting changes and quitting Trama.

To clarify the objective before work begins, enable **Brainstorm** in **New task** and choose **Generate questions**. Codex or Claude Code can ask up to five questions. Answer the ones that help, then choose **Start task**. Trama passes your answers to the agent and keeps them in the task history. Demo shows a sample question.

For Claude Code tasks, **Activity** shows replies as they arrive, along with file reads, searches, and other tool activity. The status shows how long it has been since the last update, including while Trama waits for a response.

Trama recognizes static HTML sites, Node.js build scripts (npm, pnpm, Yarn and Bun), Vite, Next.js and Nuxt development servers, Go HTTP servers with a known local address, Django projects, and `scripts/build-app.sh` for macOS apps. When supported by the server, Trama selects a separate loopback port for each task. For example, a Go webapp exposing `-addr` is started with `go run . -addr 127.0.0.1:$TRAMA_PORT` and tested with `go test ./...`. The preview server stays running while you try the feature and stops when the preview is stopped, replaced, or the task leaves review. App previews launch in a separate instance. Quit a launched app before replacing its build.

Activity and review open directly in the main project window. Use **Tasks** in the review header to return to the task board and choose **New task** to start another agent in a separate worktree of the same project. Switch among **Board**, **List** and **Dependencies** to see proposals by status, inspect individual task history or follow prerequisites across implementation stages. Each task displays its worktree path and base commit. Trama highlights files shared by proposals in review or awaiting merge.

When you quit Trama, open worktrees, review comments and test results are saved. The last project opens automatically the next time you launch the app. Choose **Open review** to return to a proposal, or **Resume** to continue an interrupted agent run. Tests for a changed diff are marked as previous results. If a worktree is missing, the task history includes the last saved diff when available.

## Analysis, review and planning tasks

Choose a task type in **New task** based on the expected outcome.

| Type | Result |
| --- | --- |
| Development | Git proposal, verification and preview |
| Analysis | Markdown report with evidence and conclusions |
| Review | Report with findings, severity and file references |
| Planning | Implementation plan with proposed follow-up tasks |

Analysis, Review and Planning use the same agent, brainstorm and revision workflow. Read the report in **Result**, then use **Request changes** to refine it or **Approve result** to archive the reviewed document. Approved reports appear in **Documents**, where you can search them, open their Markdown files in Finder, export copies, and navigate to their source tasks. These task types preserve the base repository and do not create proposal branches.

After approving an Analysis result, choose **Create planning task** to prepare a plan from the report. For a Review or Planning result, choose **Create task** beside a finding or proposed task. In a plan, **Create all tasks** prepares the complete set of follow-ups. Trama creates persistent planned tasks once per finding or plan item. Each task remains linked to its source and prerequisites.

In **Tasks → Planned**, select a task and choose **Configure task** to edit the objective or select an agent and skill. **Save draft** keeps the changes for later, and **Start task** launches the agent. **Start ready** launches the currently unblocked drafts using their saved settings. A prerequisite Development task must be merged into the new task's base, and a prerequisite report must be approved. A blocked task displays its prerequisites and remains planned until it is ready. Drafts may be discarded and restored. Each agent receives its source report as context.

## Automatic model routing

Open **Model routing** in the project toolbar or **Set up Jev…** in **New task**. Enter a [TypeSafe API key](https://console.typesafe.ai) once. Trama saves it in the macOS Keychain and uses it across projects. You can also launch Trama from a shell with `TYPESAFE_API_KEY` set in its environment. If you use that method, remove the variable from the launch environment to keep routing disabled after restarting the app.

Choose a routing profile in **Model routing**. The preference is saved across projects and app launches, and applies to new agent runs.

| Profile | Model selection |
| --- | --- |
| **Economy** | Favors fast models and reserves advanced models for clearly complex assignments. |
| **Balanced** (default) | Uses fast models for simple work, balanced models for routine work and advanced models for complex work. |
| **Quality** | Uses balanced or advanced models and escalates earlier when the assignment may be complex. |

Jev classifies the complexity, criticality and visual requirements of the concrete assignment. Trama applies the selected profile to a provider-specific model family. Critical assignments can select the strongest available model in every profile, and visual work can use Terra when available. Codex selects the preferred available Luna, Sol, Astra or Terra model from its cached catalog, with built-in candidates for a fresh installation. Claude Code uses the `haiku`, `sonnet` and `opus` aliases, which resolve through the configured provider, including Amazon Bedrock. Reasoning uses the selected model's CLI defaults.

Brainstorm, Supervisor replies, task start, restart and review feedback each trigger a fresh primary-model decision. For delegation, the native agents receive a model-selection tool and instructions to ask Jev about each specific assignment before spawning a subagent. This includes both Review Go Changes reviewers. The native CLI applies the selected model. A CLI or agent that skips the tool call or overrides the requested model may use its own default. **Activity** records the applied profile, classification, selected model and confidence alongside the model reported by the CLI.

Trama uses the provider defaults if the key is absent. If Jev is unavailable or returns an invalid classification, Economy and Balanced use the available balanced model, while Quality uses the available advanced model. The objective, clarification answers, review feedback and delegated prompts are sent to TypeSafe for classification. The API key remains in Trama's daemon and Keychain. [TypeSafe API](https://api.typesafe.ai/docs)

## Configure verification

Open **Verification profile** from **Overview** or **Tests**. Trama suggests the detected test and supported build commands when setting up a profile. Add, edit, remove or move checks to set their execution order.

**Run all** executes every saved check. Use **Run** or **Run again** on an individual check to execute it separately. Failed checks leave their logs available, and subsequent checks continue in order unless the worktree changes. A check runs for up to 90 seconds.

Enable **Automatically verify new revisions** and select **Auto** on the checks you want to run whenever an agent prepares a new review. Automatic verification runs in the background once per revision. Reopening a review keeps its recorded results, including results for earlier revisions. A verification interrupted by quitting or by a worktree change can be rerun explicitly.

Optionally choose Codex or Claude Code as the **Independent reviewer**. After the automatic checks pass, the reviewer inspects an isolated export of the exact proposal and its diff against the original base. The report and findings appear in **Tests** for the reviewed revision. Set **Automatic repairs** to allow one to three correction attempts per task when configured checks fail or the review reports actionable findings. Trama runs the worker again in its existing worktree, then verifies each new revision. It stops automatically at the configured limit, on an unchanged revision, or when draft human review comments are present. The final proposal remains available for approval.

The **Tasks** page keeps a history of each objective, its summary, affected files, activity, and the latest test result when available. Choose **Review Go Changes** with **Codex** to add two review passes to a Go task, or select a committed project skill with **Claude Code**. [Skills and subagents](skills.md)

## Edit and manage repository files

Open **Repository → Project Files** to edit UTF-8 files up to 2 MiB. Save with ⌘S. If the file changed on disk while you were editing, Trama preserves your text when the save conflicts.

Open **Local Changes** from **Repository**, the worktree status in **Overview**, or the new-task form. Inspect staged, unstaged, and untracked files, stage individual files or all changes, and commit the staged changes. **Stash changes** saves the current changes, including untracked files. In **Stashes**, use **Apply** from a clean working tree to restore the files and their staged state while keeping the stash.

## Merge a proposal

**Repository** shows commits on the current branch and branches created from tasks, including ones already merged. Select a commit or branch to inspect its diff. You can copy a commit hash and restore a proposal branch deleted outside the app.

To merge a proposal, check out its target branch with a clean working tree and select the proposal in **Branches**. If the target has advanced since the task started, Trama checks the three-way merge first. If it finds a conflict, the proposed changes stay on the proposal branch. [Git merge-tree](https://git-scm.com/docs/git-merge-tree)

## Open a pull request

Use **Create PR** in **Repository → Branches** for an unmerged proposal. Trama prepares an editable draft from the task objective, recent activity, summary, changed files, and the matching test result when available. Review the draft for private information before publishing it.

**Push branch and create PR** pushes the reviewed commit to `origin` and opens a pull request against the original target branch. This requires a GitHub.com HTTPS or SSH origin, push access, and GitHub CLI signed in with `gh auth login`. If PR creation fails after the push, the remote branch remains available.

[Back to Trama](../README.md)
