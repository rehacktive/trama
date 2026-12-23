import SwiftUI

struct ProjectView: View {
    @ObservedObject var workspace: Workspace
    @Binding var showsCommandPalette: Bool
    @State private var page: Page? = .supervisor
    @State private var supervisorDraft = SupervisorDraft()
    @AppStorage("taskPresentation") private var taskPresentation: TaskPresentation = .board
    @State private var paletteSelection: CommandPaletteItem?
    @State private var lastReadSupervisorTime: Int64 = 0
    @State private var selectedTask: String?
    @State private var reviewTask: String?
    @State private var showsGoal = false
    @State private var taskDraft: TaskDraft?
    @State private var gitTab: GitPaneTab = .commits
    @State private var selectedBranch: String?
    @State private var selectedCommit: String?
    @State private var showsProjectFiles = false
    @State private var showsLocalChanges = false
    @State private var showsVerificationProfile = false
    @State private var showsModelRouting = false

    private enum Page: String, CaseIterable, Identifiable {
        case supervisor, overview, tasks, documents, skills, repository
        var id: Self { self }

        var label: String {
            switch self {
            case .supervisor: "Supervisor"
            case .overview: "Overview"
            case .tasks: "Tasks"
            case .documents: "Documents"
            case .skills: "Skills"
            case .repository: "Repository"
            }
        }

        var icon: String {
            switch self {
            case .supervisor: "person.2.wave.2"
            case .overview: "square.grid.2x2"
            case .tasks: "list.bullet.rectangle"
            case .documents: "books.vertical"
            case .skills: "sparkles"
            case .repository: "arrow.triangle.branch"
            }
        }
    }

    var body: some View {
        projectContent
            .alert("Unsaved changes", isPresented: showDiscard, presenting: workspace.pendingAction) { action in
                Button("Discard changes", role: .destructive) { workspace.perform(action) }
                Button("Cancel", role: .cancel) { workspace.pendingAction = nil }
            } message: { _ in
                Text("Continuing will discard your edits to the current file.")
            }
            .alert("Git repository required", isPresented: showRepositoryInitialization, presenting: workspace.repositoryInitialization) { initialization in
                Button("Initialize Git repository") { workspace.initializeProject(at: initialization.path) }
                Button("Cancel", role: .cancel) { workspace.repositoryInitialization = nil }
            } message: { initialization in
                Text("\(initialization.message)\n\nTrama can initialize Git in:\n\(initialization.path)\n\nYou can choose files for the first commit in Local Changes.")
            }
            .alert("Operation failed", isPresented: showError) {
                Button("OK") { workspace.errorMessage = nil }
            } message: {
                Text(workspace.errorMessage ?? "")
            }
    }

    private var projectContent: some View {
        NavigationSplitView {
            List(Page.allCases, selection: $page) { item in
                HStack {
                    Label {
                        Text(item.label)
                    } icon: {
                        Image(systemName: item.icon)
                            .foregroundStyle(page == item ? TramaTheme.accent : TramaTheme.muted)
                    }
                    Spacer(minLength: 4)
                    if item == .supervisor, unreadSupervisorUpdates > 0 {
                        Text(unreadSupervisorUpdates.formatted())
                            .foregroundStyle(TramaTheme.accent)
                            .accessibilityLabel("\(unreadSupervisorUpdates) unread supervisor updates")
                    }
                    if item == .tasks, !workspace.tasks.isEmpty {
                        Text(workspace.tasks.count.formatted())
                            .font(TramaTheme.font)
                            .foregroundStyle(TramaTheme.muted)
                    }
                    if item == .documents {
                        let count = workspace.tasks.filter { $0.state == .accepted && !$0.isDevelopment }.count
                        if count > 0 { Text(count.formatted()).font(TramaTheme.font).foregroundStyle(TramaTheme.muted) }
                    }
                    if workspace.hasChanges, item == (openSkill == nil ? .repository : .skills) {
                        Image(systemName: "circle.fill").font(.system(size: 6))
                            .foregroundStyle(TramaTheme.warning)
                            .accessibilityLabel("Unsaved changes")
                    }
                }
                .tag(item)
            }
            .listStyle(.sidebar)
            .scrollContentBackground(.hidden)
            .background(TramaTheme.sidebar)
            .disabled(workspace.project == nil || workspace.busy)
            .navigationTitle("Trama")
            .navigationSplitViewColumnWidth(min: 155, ideal: 185, max: 220)
        } detail: {
            if let project = workspace.project {
                switch page ?? .supervisor {
                case .supervisor:
                    SupervisorView(workspace: workspace, draft: $supervisorDraft, openTask: showTask, openFile: showFile)
                case .overview:
                    DashboardView(
                        project: project, tasks: workspace.tasks, busy: workspace.busy,
                        regeneratingAnalysis: workspace.regeneratingAnalysis,
                        openTask: showTask, goalAction: openGoal, regenerateAnalysis: workspace.regenerateAnalysis,
                        openLocalChanges: { showsLocalChanges = true },
                        configureVerification: { showsVerificationProfile = true }
                    )
                case .tasks:
                    if let reviewTask, workspace.goal?.id == reviewTask {
                        GoalView(workspace: workspace, openCreatedTask: showTask,
                                 closeTask: closeReview, showRepository: showReviewedBranch,
                                 newTask: openGoal)
                            .id(reviewTask)
                    } else {
                        TaskHistoryView(workspace: workspace, selection: $selectedTask, presentation: $taskPresentation,
                                        newGoal: openGoal, openGoal: openExistingGoal, openBranch: showBranch)
                    }
                case .documents:
                    ProjectDocumentsView(workspace: workspace, openTask: showTask)
                case .skills:
                    SkillsView(workspace: workspace, openSkill: openSkill)
                case .repository:
                    GitPane(
                        workspace: workspace, project: project, tab: $gitTab,
                        selectedBranch: $selectedBranch, selectedCommit: $selectedCommit,
                        showsProjectFiles: $showsProjectFiles, openLocalChanges: { showsLocalChanges = true }
                    )
                }
            } else {
                ContentUnavailableView {
                    Label("Open or create a Git project", systemImage: "folder")
                } description: {
                    Text("Explore the project and track objectives, results, and tests.")
                } actions: {
                    Button("Open Project") { workspace.request(.chooseProject) }
                        .buttonStyle(TramaButtonStyle.primary)
                        .disabled(workspace.busy)
                    Button("New Project") { workspace.request(.createProject) }
                        .buttonStyle(TramaButtonStyle.secondary)
                        .disabled(workspace.busy)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(TramaTheme.canvas)
            }
        }
        .navigationTitle(workspace.project.map { URL(fileURLWithPath: $0.root).lastPathComponent } ?? "Trama")
        .toolbar {
            ToolbarItemGroup(placement: .navigation) {
                Button("Open Project", systemImage: "folder") { workspace.request(.chooseProject) }
                    .disabled(workspace.busy)
                Button("New Project", systemImage: "folder.badge.plus") { workspace.request(.createProject) }
                    .disabled(workspace.busy)
            }
            ToolbarItemGroup(placement: .primaryAction) {
                if workspace.busy { ProgressView().controlSize(.small) }
                Button("Command Palette", systemImage: "magnifyingglass") { showsCommandPalette = true }
                    .disabled(workspace.busy)
                    .help("Search tasks, files and actions (⌘K)")
                Button("Refresh project", systemImage: "arrow.clockwise") { workspace.refresh() }
                    .disabled(workspace.project == nil || workspace.busy)
                Button("Model routing", systemImage: "cpu") { showsModelRouting = true }
                    .disabled(workspace.project == nil || workspace.busy)
                if (page == .repository && showsProjectFiles) || (page == .skills && openSkill != nil) {
                    Button("Save File", systemImage: "square.and.arrow.down") { workspace.save() }
                        .disabled(!workspace.hasChanges || workspace.busy)
                }
            }
        }
        .onChange(of: workspace.project?.id) {
            page = .supervisor
            lastReadSupervisorTime = 0
            selectedTask = nil
            reviewTask = nil
            supervisorDraft = SupervisorDraft()
            gitTab = workspace.project?.proposals?.isEmpty == false ? .branches : .commits
            selectedBranch = nil
            selectedCommit = nil
            showsProjectFiles = false
        }
        .onChange(of: page) { markSupervisorUpdatesRead() }
        .onChange(of: workspace.supervisor?.updates.last?.time) { markSupervisorUpdatesRead() }
        .sheet(isPresented: $showsCommandPalette, onDismiss: runPaletteSelection) {
            CommandPaletteView(items: paletteItems) { item in
                paletteSelection = item
                showsCommandPalette = false
            }
        }
        .sheet(isPresented: $showsGoal, onDismiss: selectLatestTask) { GoalView(workspace: workspace, draft: taskDraft, openCreatedTask: showTask) }
        .sheet(isPresented: $showsLocalChanges) { LocalChangesView(workspace: workspace) }
        .sheet(isPresented: $showsVerificationProfile) {
            VerificationProfileEditor(profile: workspace.project?.verificationProfile,
                                      suggestions: workspace.project?.suggestedChecks ?? [],
                                      save: workspace.saveVerificationProfile)
        }
        .sheet(isPresented: $showsModelRouting) {
            ModelRoutingEditor(configured: workspace.routingConfigured, profile: workspace.routingProfile,
                               save: workspace.saveRoutingSettings)
        }
    }

    private var unreadSupervisorUpdates: Int {
        guard page != .supervisor else { return 0 }
        return workspace.supervisor?.updates.filter { $0.time > lastReadSupervisorTime }.count ?? 0
    }

    private func markSupervisorUpdatesRead() {
        if page == .supervisor, let time = workspace.supervisor?.updates.last?.time {
            lastReadSupervisorTime = max(lastReadSupervisorTime, time)
        }
    }

    private var openSkill: SkillFile? { workspace.openPath.flatMap(SkillFile.init(path:)) }

    private var paletteItems: [CommandPaletteItem] {
        var items = [
            CommandPaletteItem(id: "open-project", title: "Open Project", detail: "Action", icon: "folder") {
                workspace.request(.chooseProject)
            },
            CommandPaletteItem(id: "create-project", title: "New Project", detail: "Action", icon: "folder.badge.plus") {
                workspace.request(.createProject)
            }
        ]
        guard let project = workspace.project else { return items }
        items += Page.allCases.map { item in
            CommandPaletteItem(id: "page/\(item.rawValue)", title: item.label, detail: "Go to view", icon: item.icon) {
                page = item
                if item == .tasks { closeReview() }
            }
        }
        items += [
            CommandPaletteItem(id: "new-task", title: "New task", detail: "Action", icon: "plus", action: openGoal),
            CommandPaletteItem(id: "board", title: "Task board", detail: "Go to view", icon: "rectangle.split.3x1") {
                closeReview()
                taskPresentation = .board
            },
            CommandPaletteItem(id: "dependencies", title: "Task dependencies", detail: "Go to view", icon: "point.3.connected.trianglepath") {
                closeReview()
                taskPresentation = .dependencies
            },
            CommandPaletteItem(id: "refresh", title: "Refresh project", detail: "Action", icon: "arrow.clockwise", action: workspace.refresh),
            CommandPaletteItem(id: "local-changes", title: "Local Changes", detail: "Action", icon: "circle.lefthalf.filled") {
                showsLocalChanges = true
            },
            CommandPaletteItem(id: "verification", title: "Verification profile", detail: "Settings", icon: "checklist") {
                showsVerificationProfile = true
            },
            CommandPaletteItem(id: "routing", title: "Model routing", detail: "Settings", icon: "cpu") {
                showsModelRouting = true
            }
        ]
        items += workspace.tasks.map { task in
            CommandPaletteItem(id: "task/\(task.id)", title: task.displayTitle,
                               detail: "Task · \(task.statusLabel) · \(task.agentName)", icon: task.statusIcon) {
                showTask(task.id)
            }
        }
        items += project.files.map { path in
            CommandPaletteItem(id: "file/\(path)", title: (path as NSString).lastPathComponent,
                               detail: path, icon: "doc.text") { showFile(path) }
        }
        return items
    }

    private func runPaletteSelection() {
        let selection = paletteSelection
        paletteSelection = nil
        guard !workspace.busy else { return }
        selection?.action()
    }

    private func showFile(_ path: String) {
        guard !workspace.busy else { return }
        showsProjectFiles = true
        page = .repository
        if workspace.openPath != path { workspace.request(.openFile(path)) }
    }

    private func openGoal() {
        guard !workspace.busy else { return }
        taskDraft = nil
        reviewTask = nil
        workspace.newGoal()
        showsGoal = true
    }

    private func openExistingGoal(_ id: String) {
        guard !workspace.busy else { return }
        taskDraft = nil
        if let task = workspace.tasks.first(where: { $0.id == id }), task.state == .planned {
            taskDraft = TaskDraft(task: task)
            reviewTask = nil
            workspace.newGoal()
            showsGoal = true
        } else {
            workspace.openTask(id)
            if workspace.goal?.id == id {
                selectedTask = id
                reviewTask = id
                page = .tasks
            }
        }
    }

    private func showTask(_ id: String) {
        guard let task = workspace.tasks.first(where: { $0.id == id }) else { return }
        selectedTask = id
        page = .tasks
        if task.state == .queued {
            showBranch(id)
        } else if workspace.goal?.id == id && task.state.isOpen {
            reviewTask = id
        } else if !workspace.busy && task.state.isOpen {
            openExistingGoal(id)
        } else {
            reviewTask = nil
            taskPresentation = .list
            if !workspace.busy { workspace.newGoal() }
        }
    }

    private func selectLatestTask() {
        guard let goal = workspace.goal else { return }
        showTask(goal.id)
    }

    private func closeReview() {
        workspace.newGoal()
        reviewTask = nil
        page = .tasks
    }

    private func showReviewedBranch() {
        guard let goal = workspace.goal else { return }
        showBranch(goal.id)
    }

    private func showBranch(_ id: String) {
        gitTab = .branches
        selectedBranch = id
        showsProjectFiles = false
        reviewTask = nil
        if !workspace.busy { workspace.newGoal() }
        page = .repository
    }

    private var showDiscard: Binding<Bool> {
        Binding(get: { workspace.pendingAction != nil }, set: { if !$0 { workspace.pendingAction = nil } })
    }

    private var showRepositoryInitialization: Binding<Bool> {
        Binding(get: { workspace.repositoryInitialization != nil },
                set: { if !$0 { workspace.repositoryInitialization = nil } })
    }

    private var showError: Binding<Bool> {
        Binding(get: { workspace.errorMessage != nil }, set: { if !$0 { workspace.errorMessage = nil } })
    }
}
