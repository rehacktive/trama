import AppKit
import SwiftUI

enum TaskPresentation: String, CaseIterable {
    case board = "Board", list = "List", dependencies = "Dependencies"
}

struct TaskHistoryView: View {
    @ObservedObject var workspace: Workspace
    @Binding var selection: String?
    @Binding var presentation: TaskPresentation
    let newGoal: () -> Void
    let openGoal: (String) -> Void
    let openBranch: (String) -> Void
    @State private var filter: Filter = .all
    private enum Filter: String, CaseIterable {
        case all = "All", planned = "Planned", active = "Active", completed = "Completed"
    }

    private var visibleTasks: [GoalInfo] {
        switch filter {
        case .all: workspace.tasks
        case .planned:
            workspace.tasks.filter { $0.state == .planned }.sorted {
                let first = $0.sourceTaskId ?? $0.id
                let second = $1.sourceTaskId ?? $1.id
                if first == second { return ($0.sourceItem ?? 0) < ($1.sourceItem ?? 0) }
                return first < second
            }
        case .active: workspace.tasks.filter { $0.state.isOpen || $0.state == .queued }
        case .completed: workspace.tasks.filter { !$0.state.isOpen && $0.state != .queued && $0.state != .planned }
        }
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack {
                Text("Project tasks").font(TramaTheme.emphasis)
                let running = workspace.tasks.filter { $0.state == .running }.count
                if running > 0 {
                    Text("\(running) running").font(TramaTheme.font).foregroundStyle(TramaTheme.muted)
                }
                Spacer()
                if (presentation != .list || filter == .planned), !workspace.readyDrafts.isEmpty {
                    Button("Start \(workspace.readyDrafts.count) ready", systemImage: "play.fill") {
                        workspace.startReadyDrafts { id in
                            filter = .active
                            selection = id
                        }
                    }
                    .buttonStyle(TramaButtonStyle.secondary)
                    .disabled(workspace.busy || workspace.hasChanges || workspace.project?.dirty == true)
                    .help("Start all planned tasks whose prerequisites are complete, using their saved agent settings")
                }
                Button("New task", systemImage: "plus", action: newGoal)
                    .buttonStyle(TramaButtonStyle.primary)
                    .disabled(workspace.busy)
            }
            .padding(18)
            HStack(spacing: 12) {
                Picker("Task view", selection: $presentation) {
                    ForEach(TaskPresentation.allCases, id: \.self) { Text($0.rawValue).tag($0) }
                }
                .pickerStyle(.segmented).labelsHidden()
                .frame(maxWidth: 320)
                Spacer()
                if presentation == .list {
                    Picker("Filter tasks", selection: $filter) {
                        ForEach(Filter.allCases, id: \.self) { Text($0.rawValue).tag($0) }
                    }
                    .pickerStyle(.segmented).labelsHidden()
                    .frame(maxWidth: 320)
                }
            }
            .padding(.horizontal, 18).padding(.bottom, 12)
            TramaDivider()

            if presentation == .board {
                TaskBoardView(workspace: workspace, selectTask: selectFromBoard)
            } else if presentation == .dependencies {
                TaskDependenciesView(workspace: workspace, selectTask: selectFromBoard)
            } else if visibleTasks.isEmpty {
                ContentUnavailableView("No \(filter == .all ? "" : filter.rawValue.lowercased() + " ")tasks", systemImage: "list.bullet.rectangle")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                HSplitView {
                    List(visibleTasks, selection: $selection) { task in
                        TaskRow(task: task).tag(task.id)
                    }
                    .listStyle(.inset)
                    .scrollContentBackground(.hidden)
                    .frame(minWidth: 165, idealWidth: 235, maxWidth: 310, maxHeight: .infinity)
                    .background(TramaTheme.sidebar)

                    if let task = workspace.tasks.first(where: { $0.id == selection }) {
                        TaskDetailPane(workspace: workspace, task: task, openGoal: { openGoal(task.id) },
                                       openBranch: { openBranch(task.id) },
                                       selectTask: { filter = .all; selection = $0 }).id(task.id)
                            .frame(minWidth: 280, maxWidth: .infinity)
                    } else {
                        ContentUnavailableView("Select a task", systemImage: "list.bullet.rectangle")
                            .frame(minWidth: 280, maxWidth: .infinity)
                    }
                }
            }
        }
        .background(TramaTheme.canvas)
        .onChange(of: workspace.tasks.map(\.id), initial: true) {
            if !workspace.tasks.contains(where: { $0.id == selection }) { selection = workspace.tasks.first?.id }
        }
        .onChange(of: filter) {
            if !visibleTasks.contains(where: { $0.id == selection }) { selection = visibleTasks.first?.id }
        }
        .onChange(of: selection) {
            if let selection, !visibleTasks.contains(where: { $0.id == selection }) { filter = .all }
        }
        .onChange(of: visibleTasks.map(\.id)) {
            if let selection, !visibleTasks.contains(where: { $0.id == selection }) && filter != .all {
                self.selection = visibleTasks.first?.id
            }
        }
    }

    private func selectFromBoard(_ id: String) {
        selection = id
        if workspace.tasks.contains(where: { $0.id == id && $0.state.isOpen }) {
            openGoal(id)
        } else if workspace.tasks.contains(where: { $0.id == id && $0.state == .queued }) {
            openBranch(id)
        } else {
            filter = .all
            presentation = .list
        }
    }
}

struct TaskRow: View {
    let task: GoalInfo

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(task.displayTitle).font(TramaTheme.emphasis).lineLimit(2)
            HStack(spacing: 8) {
                Label(task.taskKind.label, systemImage: task.taskKind.icon)
                Text(task.date, format: .dateTime.day().month(.abbreviated).hour().minute())
            }
            .font(TramaTheme.font).foregroundStyle(TramaTheme.muted)
            HStack(spacing: 8) {
                Label(task.statusLabel, systemImage: task.statusIcon)
                    .foregroundStyle(task.state == .running ? TramaTheme.accent : task.outcome == "failed" ? TramaTheme.failure : TramaTheme.muted)
                if let verification = task.verification {
                    Label(task.revision == verification.revision ? verification.status.label : "Tests for a previous diff", systemImage: "testtube.2")
                }
                if let results = task.checkResults, !results.isEmpty, !task.checksRunning {
                    let current = results.filter { $0.result.revision == task.revision }
                    let failed = current.filter { $0.result.status != .passed }.count
                    Label(current.isEmpty ? "Previous checks" : failed > 0 ? "\(failed) failed" : "\(current.count) passed",
                          systemImage: "checklist")
                }
            }
            .font(TramaTheme.font)
            .foregroundStyle(TramaTheme.muted)
            .lineLimit(1)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.vertical, 4)
        .contentShape(Rectangle())
    }
}

private struct TaskDetailPane: View {
    @ObservedObject var workspace: Workspace
    let task: GoalInfo
    let openGoal: () -> Void
    let openBranch: () -> Void
    let selectTask: (String) -> Void
    @State private var loaded: GoalInfo?
    @State private var error: String?
    @State private var confirmDiscard = false

    private var current: GoalInfo {
        if let goal = workspace.goal, goal.id == task.id { return goal }
        if let loaded, loaded.updatedAt == task.updatedAt, loaded.state == task.state { return loaded }
        return task
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if task.state.isOpen {
                    HStack {
                        Button(task.state == .running ? "View activity" : "Open review", systemImage: task.statusIcon, action: openGoal)
                            .buttonStyle(TramaButtonStyle.primary)
                            .disabled(workspace.busy)
                        if task.state == .running {
                            Button(task.stopRequested == true ? "Stopping…" : "Stop", systemImage: "stop.circle", role: .destructive) {
                                workspace.cancelGoal(task.id)
                            }
                            .disabled(workspace.busy || task.stopRequested == true)
                        } else {
                            Button(task.outcome == "interrupted" ? "Resume" : "Restart", systemImage: "arrow.clockwise") { workspace.restartGoal(task.id) }
                                .buttonStyle(TramaButtonStyle.secondary)
                                .disabled(workspace.busy || task.checksRunning)
                        }
                    }
                }
                if task.state == .planned {
                    HStack {
                        Button("Configure task", systemImage: "slider.horizontal.3", action: openGoal)
                            .buttonStyle(TramaButtonStyle.primary)
                        Button("Discard draft", role: .destructive) { confirmDiscard = true }
                    }
                    .disabled(workspace.busy)
                    if !workspace.blockers(for: task).isEmpty {
                        Label("Waiting for prerequisites", systemImage: "link")
                            .foregroundStyle(TramaTheme.warning)
                    } else {
                        Label("Ready to start", systemImage: "checkmark.circle")
                            .foregroundStyle(TramaTheme.success)
                    }
                }
                if task.state == .queued {
                    Button("Open branch", systemImage: "arrow.triangle.branch", action: openBranch)
                        .buttonStyle(TramaButtonStyle.primary)
                        .disabled(workspace.busy)
                }
                if task.state == .discarded, task.sourceItem != nil, task.baseCommit.isEmpty {
                    Button("Restore draft", systemImage: "arrow.uturn.backward") { workspace.restorePlanned(task) }
                        .buttonStyle(TramaButtonStyle.secondary).disabled(workspace.busy)
                }
                if current.state == .review || current.state == .queued {
                    let overlapping = workspace.overlappingFiles(for: current)
                    if !overlapping.isEmpty {
                        VStack(alignment: .leading, spacing: 6) {
                            Label("Files changed in other proposals", systemImage: "exclamationmark.triangle")
                                .foregroundStyle(TramaTheme.warning)
                            Text(overlapping.joined(separator: "\n")).font(TramaTheme.font).textSelection(.enabled)
                        }
                        .projectCard()
                    }
                }
                TaskDetails(task: current)
                if !current.isDevelopment && current.state != .running && current.state != .planned && !current.baseCommit.isEmpty {
                    TaskResultView(task: current, followUps: workspace.tasks,
                                   createFollowUps: { items in workspace.createFollowUps(source: current, items: items, completion: selectTask) },
                                   openTask: selectTask)
                    .disabled(workspace.busy)
                }
                relatedTasks(current)
                if current.activity?.isEmpty == false {
                    VStack(alignment: .leading, spacing: 10) {
                        Text("Activity").font(TramaTheme.emphasis)
                        GoalActivityRows(events: current.activity ?? [])
                    }
                    .projectCard()
                }
                if let error {
                    Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(TramaTheme.warning)
                }
            }
            .padding(20)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .task(id: task.updatedAt) {
            guard task.state != .running else { return }
            error = nil
            do {
                let result = try await workspace.fetchTask(projectID: task.projectId, taskID: task.id)
                if !Task.isCancelled { loaded = result }
            } catch {
                if !Task.isCancelled { self.error = error.localizedDescription }
            }
        }
        .alert("Discard planned task?", isPresented: $confirmDiscard) {
            Button("Cancel", role: .cancel) {}
            Button("Discard", role: .destructive) { workspace.discardPlanned(task) }
        }
    }

    @ViewBuilder private func relatedTasks(_ task: GoalInfo) -> some View {
        let parent = workspace.tasks.first { $0.id == task.sourceTaskId }
        let children = workspace.tasks.filter { $0.sourceTaskId == task.id }
        let prerequisites = (task.dependsOn ?? []).compactMap { id in workspace.tasks.first { $0.id == id } }
        if parent != nil || !children.isEmpty || !prerequisites.isEmpty {
            VStack(alignment: .leading, spacing: 10) {
                if let parent {
                    Text("Source task").font(TramaTheme.emphasis)
                    Button { selectTask(parent.id) } label: { TaskRow(task: parent) }
                        .buttonStyle(.plain)
                }
                if !prerequisites.isEmpty {
                    Text("Prerequisites").font(TramaTheme.emphasis)
                    ForEach(prerequisites) { dependency in
                        Button { selectTask(dependency.id) } label: { TaskRow(task: dependency) }
                            .buttonStyle(.plain)
                    }
                }
                if !children.isEmpty {
                    Text("Follow-up tasks").font(TramaTheme.emphasis)
                    ForEach(children) { child in
                        Button { selectTask(child.id) } label: { TaskRow(task: child) }
                            .buttonStyle(.plain)
                    }
                }
            }
            .projectCard()
        }
    }
}

struct TaskDetails: View {
    let task: GoalInfo
    var showsTests = true
    var showsWorktreeAction = true

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            HStack(spacing: 12) {
                Label(task.taskKind.label, systemImage: task.taskKind.icon)
                Label(task.statusLabel, systemImage: task.statusIcon)
                Text(task.date, format: .dateTime.day().month(.abbreviated).year().hour().minute())
                if !task.branch.isEmpty { Label(task.branch, systemImage: "arrow.triangle.branch") }
                if task.agentId != nil { Text(task.agentName) }
            }
            .font(TramaTheme.font)
            .foregroundStyle(TramaTheme.muted)

            if let path = task.worktreePath {
                VStack(alignment: .leading, spacing: 5) {
                    HStack {
                        Label("Worktree · \(task.baseCommit.prefix(8))", systemImage: "folder")
                            .foregroundStyle(TramaTheme.muted)
                        Spacer()
                        if showsWorktreeAction {
                            OpenWorktreeButton(path: path)
                        }
                    }
                    Text(path).textSelection(.enabled)
                    if showsWorktreeAction, task.isDevelopment, task.state.isOpen {
                        Text("Merge the accepted proposal into \(task.branch) to update the project folder.")
                            .foregroundStyle(TramaTheme.muted)
                    }
                }
                .font(TramaTheme.font)
            }

            if let execution = task.execution {
                VStack(alignment: .leading, spacing: 5) {
                    Text("Execution settings").font(TramaTheme.emphasis)
                    if execution.automatic == true {
                        Text("Jev · Automatic model routing")
                        if let selected = task.activity?.last(where: { $0.kind == "routing" && $0.message.contains("Primary agent") }) {
                            if let model = selected.requestedModel {
                                Text("Selected · \(model)")
                                if let detail = selected.detail { Text(detail) }
                            } else {
                                Text(selected.detail ?? "Provider default")
                            }
                        }
                    } else {
                        Text("Primary · \(execution.primary.summary(defaultModel: "Provider default"))")
                        Text("Subagents · \(execution.subagents.summary(defaultModel: "Inherit"))")
                        if task.agentId == "codex", task.skillId == "review-go-changes" {
                            Text("Correctness reviewer · \(execution.reviewGo.correctness.summary(defaultModel: "Inherit"))")
                            Text("Test coverage reviewer · \(execution.reviewGo.testCoverage.summary(defaultModel: "Inherit"))")
                        }
                    }
                }
                .font(TramaTheme.font)
                .foregroundStyle(TramaTheme.muted)
                .textSelection(.enabled)
            }

            VStack(alignment: .leading, spacing: 8) {
                Text("Objective").font(TramaTheme.emphasis)
                Text(task.prompt).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                if let sourceTaskId = task.sourceTaskId {
                    Label("Follow-up to task \(sourceTaskId.prefix(8))", systemImage: "arrow.turn.down.right")
                        .foregroundStyle(TramaTheme.muted)
                }
                if let clarifications = task.clarifications, !clarifications.isEmpty {
                    DisclosureGroup("Brainstorm answers") {
                        VStack(alignment: .leading, spacing: 10) {
                            ForEach(clarifications.indices, id: \.self) { index in
                                let item = clarifications[index]
                                VStack(alignment: .leading, spacing: 3) {
                                    Text(verbatim: item.question).font(TramaTheme.emphasis)
                                    Text(verbatim: item.answer)
                                }
                                .textSelection(.enabled)
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.top, 8)
                    }
                }
                if let rounds = task.feedback, !rounds.isEmpty {
                    DisclosureGroup("Review history") {
                        ForEach(rounds.indices, id: \.self) { index in
                            VStack(alignment: .leading, spacing: 4) {
                                Text(rounds[index].summary).foregroundStyle(TramaTheme.muted)
                                Text(rounds[index].feedback).font(TramaTheme.emphasis)
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .textSelection(.enabled)
                        }
                    }
                }
                if let skill = task.skillName {
                    Label(skill, systemImage: "sparkles").foregroundStyle(TramaTheme.muted)
                }
            }
            .projectCard()

            if task.state == .interrupted, let snapshot = task.savedDiff {
                DisclosureGroup("Last saved diff · \(snapshot.revision.prefix(8))") {
                    DiffFilesView(files: snapshot.files, layout: .inline)
                        .frame(minHeight: 230, idealHeight: 300)
                }
                .projectCard()
            }

            if !task.state.isOpen, let comments = task.reviewComments, !comments.isEmpty {
                DisclosureGroup("Review comments") {
                    VStack(alignment: .leading, spacing: 12) {
                        ForEach(comments) { comment in
                            VStack(alignment: .leading, spacing: 5) {
                                Text(comment.reference).font(TramaTheme.emphasis)
                                Text("\(comment.status.rawValue.capitalized) · \(comment.revision.prefix(8))")
                                    .font(TramaTheme.font).foregroundStyle(TramaTheme.muted)
                                Text(comment.text)
                            }
                            .textSelection(.enabled)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .projectCard()
            }

            VStack(alignment: .leading, spacing: 8) {
                Text("Result").font(TramaTheme.emphasis)
                Text(task.summary)
                    .foregroundStyle(task.outcome == "failed" ? TramaTheme.failure : TramaTheme.text)
                    .textSelection(.enabled)
                if let commit = task.commit {
                    Label(commit, systemImage: task.state.icon)
                        .font(TramaTheme.font).textSelection(.enabled)
                }
                if let branch = task.proposalBranch {
                    Text("\(branch) → \(task.branch)").font(TramaTheme.font).textSelection(.enabled)
                }
                if let merge = task.mergeCommit, merge != task.commit, task.state == .accepted {
                    Label(merge, systemImage: "arrow.triangle.merge")
                        .font(TramaTheme.font).textSelection(.enabled)
                }
                if let warning = task.warning {
                    Label(warning, systemImage: "exclamationmark.triangle").foregroundStyle(TramaTheme.warning)
                }
                if let files = task.files, !files.isEmpty, task.isDevelopment || task.resultError != nil {
                    TramaDivider()
                    ForEach(files) { file in
                        HStack(alignment: .firstTextBaseline) {
                            Text(file.path).font(TramaTheme.font)
                            Spacer(minLength: 10)
                            Text(file.statusLabel).font(TramaTheme.font).foregroundStyle(TramaTheme.muted)
                        }
                    }
                }
            }
            .projectCard()

            if let commands = task.localCommands, !commands.isEmpty {
                LocalCommandDetails(commands: commands).projectCard()
            }

            if showsTests && task.isDevelopment && task.state != .planned {
                if let checks = task.checkResults, !checks.isEmpty {
                    VStack(alignment: .leading, spacing: 10) {
                        Text("Verification checks").font(TramaTheme.emphasis)
                        ForEach(checks) { check in
                            CheckResultRow(recorded: check, revision: task.revision)
                        }
                    }
                    .projectCard()
                }
                if task.verification != nil || task.checkResults?.isEmpty != false {
                    VerificationDetails(verification: task.verification, revision: task.revision)
                        .projectCard()
                }
            }
        }
    }
}

struct OpenWorktreeButton: View {
    let path: String
    @State private var openFailed = false

    private var available: Bool {
        var isDirectory: ObjCBool = false
        return FileManager.default.fileExists(atPath: path, isDirectory: &isDirectory) && isDirectory.boolValue
    }

    var body: some View {
        Button("Open worktree", systemImage: "folder") {
            openFailed = !NSWorkspace.shared.open(URL(fileURLWithPath: path, isDirectory: true))
        }
        .buttonStyle(TramaButtonStyle.secondary)
        .disabled(!available)
        .help(available ? path : "The task worktree is unavailable.")
        .alert("Could not open the worktree", isPresented: $openFailed) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(path)
        }
    }
}

struct VerificationDetails: View {
    let verification: Verification?
    let revision: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 9) {
            Text("Tests").font(TramaTheme.emphasis)
            if let verification {
                HStack {
                    Label(verification.status.label, systemImage: verification.status == .passed ? "checkmark.circle" : "exclamationmark.circle")
                        .foregroundStyle(verification.status == .passed ? TramaTheme.success : TramaTheme.failure)
                    if let code = verification.exitCode { Text("Exit code \(code)") }
                    if let duration = verification.durationLabel { Text(duration) }
                    Spacer(minLength: 8)
                    Text(verification.date, format: .dateTime.day().month(.abbreviated).hour().minute())
                }
                .font(TramaTheme.font)
                if revision != verification.revision {
                    Label("This result is for a previous diff.", systemImage: "arrow.clockwise")
                        .font(TramaTheme.font).foregroundStyle(TramaTheme.muted)
                }
                Text(verification.command).font(TramaTheme.mono).textSelection(.enabled)
                if let output = verification.output, !output.isEmpty {
                    Text(verbatim: output)
                        .font(TramaTheme.mono)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(10)
                        .background(TramaTheme.editor, in: RoundedRectangle(cornerRadius: 6))
                }
                if verification.truncated == true {
                    Text("Log limited to 64 KiB").font(TramaTheme.font).foregroundStyle(TramaTheme.muted)
                }
            } else {
                Text("Not run").foregroundStyle(TramaTheme.muted)
            }
        }
    }
}
