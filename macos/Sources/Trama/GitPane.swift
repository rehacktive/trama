import AppKit
import SwiftUI

enum GitPaneTab: Hashable {
    case commits, branches
}

struct GitPane: View {
    @ObservedObject var workspace: Workspace
    let project: ProjectSnapshot
    @Binding var tab: GitPaneTab
    @Binding var selectedBranch: String?
    @Binding var selectedCommit: String?
    @Binding var showsProjectFiles: Bool
    let openLocalChanges: () -> Void
    @State private var mergeBranch: GitProposalBranch?
    @State private var prBranch: GitProposalBranch?

    private var branches: [GitProposalBranch] { project.proposals ?? [] }
    private var commits: [GitCommit] { project.commits ?? [] }

    private var selection: GitDiffSelection? {
        switch tab {
        case .branches: branches.first { $0.id == selectedBranch }.map(GitDiffSelection.branch)
        case .commits: commits.first { $0.hash == selectedCommit }.map(GitDiffSelection.commit)
        }
    }

    var body: some View {
        VStack(spacing: 0) {
            header
            TramaDivider()
            if showsProjectFiles {
                FileBrowserView(workspace: workspace)
            } else {
                HSplitView {
                    revisions.frame(minWidth: 170, idealWidth: 252, maxWidth: 325, maxHeight: .infinity)
                    preview.frame(minWidth: 320, maxWidth: .infinity, maxHeight: .infinity)
                }
            }
        }
        .background(TramaTheme.canvas)
        .onChange(of: branches.map(\.id), initial: true) {
            if !branches.contains(where: { $0.id == selectedBranch }) {
                selectedBranch = (branches.first { $0.status != .merged } ?? branches.first)?.id
            }
        }
        .onChange(of: commits.map(\.hash), initial: true) {
            if !commits.contains(where: { $0.hash == selectedCommit }) { selectedCommit = commits.first?.hash }
        }
        .sheet(item: $prBranch) { branch in
            PullRequestSheet(client: workspace.repositoryClient, project: project.id, branch: branch)
        }
        .alert("Merge the proposal?", isPresented: showMerge, presenting: mergeBranch) { branch in
            Button("Cancel", role: .cancel) {}
            Button("Merge proposal") { workspace.mergeBranch(branch) }
        } message: { branch in
            Text("Trama will merge the reviewed commit from \(branch.branch) into \(branch.target).")
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 9) {
            HStack(spacing: 12) {
                if showsProjectFiles {
                    Button("Back to Repository", systemImage: "chevron.left") { showsProjectFiles = false }
                        .labelStyle(.iconOnly)
                        .buttonStyle(TramaButtonStyle.secondary)
                        .help("Back to Repository")
                }
                Text(showsProjectFiles ? "Project Files" : "Repository")
                    .font(TramaTheme.emphasis).lineLimit(1)
                Spacer(minLength: 4)
                if !showsProjectFiles {
                    Label(project.branch == "(detached)" ? "Detached HEAD" : project.branch, systemImage: "arrow.triangle.branch")
                        .font(TramaTheme.font).foregroundStyle(TramaTheme.accent).lineLimit(1)
                        .truncationMode(.middle).help(project.branch)
                    Button("Local Changes", systemImage: "circle.lefthalf.filled", action: openLocalChanges)
                        .buttonStyle(TramaButtonStyle.secondary)
                        .fixedSize()
                        .disabled(workspace.busy)
                    Button {
                        showsProjectFiles = true
                    } label: {
                        HStack(spacing: 5) {
                            Label("Project Files", systemImage: "folder")
                            if workspace.hasChanges {
                                Circle().fill(TramaTheme.warning).frame(width: 6, height: 6)
                                    .accessibilityLabel("Unsaved changes")
                            }
                        }
                    }
                    .buttonStyle(TramaButtonStyle.secondary)
                    .fixedSize()
                }
            }
            if !showsProjectFiles, let message = workspace.gitMessage {
                Label(message, systemImage: "checkmark.circle").font(TramaTheme.font).foregroundStyle(TramaTheme.success)
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
        .background(TramaTheme.canvas)
    }

    private var revisions: some View {
        VStack(spacing: 0) {
            Picker("Git history", selection: $tab) {
                Text("Branches (\(branches.count))").tag(GitPaneTab.branches)
                Text("Commits").tag(GitPaneTab.commits)
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .padding(10)
            TramaDivider()
            if tab == .branches { branchList }
            else { commitList }
        }
        .background(TramaTheme.panel)
    }

    @ViewBuilder private var branchList: some View {
        if project.proposals == nil {
            emptyList("Branches unavailable")
        } else if branches.isEmpty {
            emptyList("No task branches")
        } else {
            List(branches, selection: $selectedBranch) { branch in
                VStack(alignment: .leading, spacing: 4) {
                    Text(title(for: branch)).font(TramaTheme.emphasis).lineLimit(2)
                    Text(branch.branch).font(TramaTheme.font).lineLimit(1).truncationMode(.middle).help(branch.branch)
                    Label(branch.status.label, systemImage: branch.status == .merged ? "checkmark.circle" : "arrow.triangle.branch")
                        .font(TramaTheme.font)
                        .foregroundStyle(branch.status == .merged ? TramaTheme.success : TramaTheme.muted)
                        .lineLimit(1)
                }
                .padding(.vertical, 5)
                .tag(branch.id)
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
            .accessibilityLabel("Task branches")
        }
    }

    @ViewBuilder private var commitList: some View {
        if project.commits == nil {
            emptyList("History unavailable")
        } else if commits.isEmpty {
            emptyList("No commits")
        } else {
            List(commits, id: \.hash, selection: $selectedCommit) { commit in
                VStack(alignment: .leading, spacing: 4) {
                    Text(commit.subject).font(TramaTheme.emphasis).lineLimit(2)
                    HStack(spacing: 6) {
                        Text(commit.hash.prefix(8)).monospaced().fixedSize()
                        Text(commit.author).lineLimit(1)
                    }
                    .font(TramaTheme.font).foregroundStyle(TramaTheme.muted)
                }
                .padding(.vertical, 5)
                .tag(commit.hash)
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
            .accessibilityLabel("Current branch commits")
        }
    }

    @ViewBuilder private var preview: some View {
        if let selection {
            VStack(spacing: 0) {
                switch selection {
                case let .branch(branch): branchHeader(branch)
                case let .commit(commit): commitHeader(commit)
                }
                TramaDivider()
                GitDiffPreview(workspace: workspace, projectID: project.id, selection: selection)
                    .id(selection.id)
            }
        } else {
            emptyPreview
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(TramaTheme.editor)
        }
    }

    @ViewBuilder private var emptyPreview: some View {
        if tab == .branches && branches.isEmpty {
            ContentUnavailableView {
                Label("No branches to display", systemImage: "arrow.triangle.branch")
            } description: {
                if project.proposals != nil { Text("Branches appear here as you accept task proposals.") }
            } actions: {
                if !commits.isEmpty {
                    Button("Show commits") { tab = .commits }
                        .buttonStyle(TramaButtonStyle.secondary)
                }
            }
        } else if tab == .commits && commits.isEmpty {
            ContentUnavailableView("No commits to display", systemImage: "clock")
        } else {
            ContentUnavailableView(tab == .branches ? "Select a branch" : "Select a commit", systemImage: "doc.text.magnifyingglass")
        }
    }

    private func branchHeader(_ branch: GitProposalBranch) -> some View {
        VStack(alignment: .leading, spacing: 7) {
            HStack(alignment: .top, spacing: 10) {
                VStack(alignment: .leading, spacing: 5) {
                    Text(title(for: branch)).font(TramaTheme.emphasis).lineLimit(2)
                    Text("\(branch.branch) → \(branch.target)")
                        .font(TramaTheme.font).foregroundStyle(TramaTheme.muted)
                        .lineLimit(1).truncationMode(.middle).help("\(branch.branch) → \(branch.target)")
                }
                Spacer(minLength: 0)
                if branch.status == .missing {
                    Button("Restore") { workspace.restoreBranch(branch) }
                        .buttonStyle(TramaButtonStyle.secondary)
                        .disabled(workspace.busy)
                } else if branch.status != .merged {
                    Button("Create PR") { prBranch = branch }
                        .buttonStyle(TramaButtonStyle.secondary)
                        .disabled(workspace.busy || (branch.status != .ready && branch.status != .otherBranch))
                        .help("Review a GitHub pull request before publishing")
                    Button("Merge") { mergeBranch = branch }
                        .buttonStyle(TramaButtonStyle.primary)
                        .disabled(branch.status != .ready || workspace.busy || workspace.hasChanges || project.dirty)
                }
                Menu {
                    Button("Copy branch name") { copy(branch.branch) }
                    Button("Copy commit hash") { copy(branch.commit) }
                } label: {
                    Label("Branch actions", systemImage: "ellipsis.circle").labelStyle(.iconOnly)
                }
                .menuStyle(.borderlessButton)
                .fixedSize()
            }
            Text(branchStatus(branch)).font(TramaTheme.font).foregroundStyle(TramaTheme.muted)
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(TramaTheme.panel)
    }

    private func commitHeader(_ commit: GitCommit) -> some View {
        HStack(alignment: .top, spacing: 10) {
            VStack(alignment: .leading, spacing: 5) {
                Text(commit.subject).font(TramaTheme.emphasis).lineLimit(2)
                HStack(spacing: 8) {
                    Text(commit.hash.prefix(8)).monospaced().help(commit.hash).fixedSize()
                    Text(commit.author).lineLimit(1)
                    if let date = try? Date(commit.date, strategy: .iso8601) {
                        Text(date, format: .dateTime.day().month().hour().minute()).lineLimit(1)
                    }
                }
                .font(TramaTheme.font).foregroundStyle(TramaTheme.muted)
            }
            Spacer(minLength: 0)
            Button("Copy hash", systemImage: "doc.on.doc") { copy(commit.hash) }
                .labelStyle(.iconOnly).help("Copy commit hash")
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(TramaTheme.panel)
    }

    private var showMerge: Binding<Bool> {
        Binding(get: { mergeBranch != nil }, set: { if !$0 { mergeBranch = nil } })
    }

    private func title(for branch: GitProposalBranch) -> String {
        workspace.tasks.first { $0.id == branch.id }?.prompt ?? branch.branch
    }

    private func branchStatus(_ branch: GitProposalBranch) -> String {
        if branch.status == .ready {
            if workspace.hasChanges { return "Save or discard your file edits before merging." }
            if project.dirty { return "The target branch has local changes." }
            return "Ready to merge into \(branch.target). Merging applies the reviewed files to the project folder."
        }
        return branch.status.label
    }

    private func emptyList(_ message: String) -> some View {
        Text(message)
            .font(TramaTheme.font)
            .foregroundStyle(TramaTheme.muted)
            .padding(12)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    private func copy(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }
}

private enum GitDiffSelection: Identifiable {
    case branch(GitProposalBranch), commit(GitCommit)

    var id: String {
        switch self {
        case let .branch(branch): "branch:\(branch.id):\(branch.commit)"
        case let .commit(commit): "commit:\(commit.hash)"
        }
    }
}

private struct GitDiffPreview: View {
    let workspace: Workspace
    let projectID: String
    let selection: GitDiffSelection
    @State private var proposal: Proposal?
    @State private var error: String?
    @State private var attempt = 0

    var body: some View {
        Group {
            if let proposal {
                if proposal.files.isEmpty {
                    ContentUnavailableView("No files changed", systemImage: "doc.text")
                } else {
                    DiffFilesView(files: proposal.files, layout: .inline)
                }
            } else if let error {
                ContentUnavailableView {
                    Label("Diff unavailable", systemImage: "exclamationmark.triangle")
                } description: {
                    Text(error)
                } actions: {
                    Button("Try again") { attempt += 1 }
                }
            } else {
                ProgressView("Loading diff…").controlSize(.small)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(TramaTheme.editor)
        .task(id: attempt) {
            error = nil
            do {
                let result: Proposal
                switch selection {
                case let .branch(branch):
                    result = try await workspace.fetchBranchDiff(projectID: projectID, branchID: branch.id)
                case let .commit(commit):
                    result = try await workspace.fetchCommitDiff(projectID: projectID, hash: commit.hash)
                }
                if !Task.isCancelled { proposal = result }
            } catch {
                if !Task.isCancelled { self.error = error.localizedDescription }
            }
        }
    }
}
