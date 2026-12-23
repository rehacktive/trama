import AppKit
import SwiftUI

@MainActor
final class Workspace: ObservableObject {
    enum Action {
        case chooseProject
        case createProject
        case openFile(String)
        case createSkill(String)
    }

    struct RepositoryInitialization {
        let path: String
        let message: String
    }

    private enum ProjectOpeningMode {
        case open, create, initialize
    }

    @Published private(set) var project: ProjectSnapshot?
    @Published private(set) var files: [FileNode] = []
    @Published private(set) var skills: [SkillFile] = []
    @Published private(set) var tasks: [GoalInfo] = []
    @Published private(set) var routingConfigured = false
    @Published private(set) var routingProfile: ModelRoutingProfile = .balanced
    @Published private(set) var supervisor: SupervisorSnapshot?
    @Published private(set) var supervisorSending = false
    @Published private(set) var supervisorError: String?
    @Published private(set) var agents: [AgentOption] = []
    @Published private(set) var openPath: String?
    @Published private(set) var busy = false
    @Published private(set) var regeneratingAnalysis = false
    @Published private(set) var goal: GoalInfo?
    @Published private(set) var proposal: Proposal?
    @Published private(set) var goalError: String?
    @Published private(set) var gitMessage: String?
    @Published private(set) var localChanges: GitLocalChanges?
    @Published private(set) var localChangesError: String?
    @Published private(set) var localChangesMessage: String?
    @Published private(set) var localChangesRevision = 0
    @Published private(set) var verifying = false
    @Published private(set) var buildingPreview = false
    @Published var text = ""
    @Published var errorMessage: String?
    @Published var pendingAction: Action?
    @Published var repositoryInitialization: RepositoryInitialization?

    private var daemon: Daemon?
    var repositoryClient: LocalClient? { daemon?.client }
    private var document: FileDocument?
    private var supervisorMonitor: Task<Void, Never>?
    private var goalMonitors: [String: Task<Void, Never>] = [:]
    private var attemptedProjectRestore = false

    var reviewComments: [ReviewComment] {
        goal?.reviewComments ?? []
    }

    var reviewDrafts: [ReviewComment] { reviewComments.filter { $0.status == .draft } }

    func overlappingFiles(for task: GoalInfo) -> [String] {
        let paths = Set((task.files ?? []).map(\.path))
        let otherPaths = Set(tasks.filter { $0.id != task.id && ($0.state == .review || $0.state == .queued) }
            .flatMap { ($0.files ?? []).map(\.path) })
        return paths.intersection(otherPaths).sorted()
    }

    var hasChanges: Bool {
        guard let document else { return false }
        return !text.utf8.elementsEqual(document.content.utf8)
    }

    func request(_ action: Action) {
        guard !busy else { return }
        if hasChanges {
            pendingAction = action
        } else {
            perform(action)
        }
    }

    func perform(_ action: Action) {
        pendingAction = nil
        switch action {
        case .chooseProject, .createProject:
            let creating: Bool
            if case .createProject = action { creating = true } else { creating = false }
            let picker = NSOpenPanel()
            picker.canChooseFiles = false
            picker.canChooseDirectories = true
            picker.allowsMultipleSelection = false
            picker.prompt = creating ? "Create Project" : "Open Project"
            if creating {
                picker.canCreateDirectories = true
                picker.message = "Choose or create an empty folder for your new Git project."
            }
            guard picker.runModal() == .OK, let url = picker.url else { return }
            loadProject(at: url.path, mode: creating ? .create : .open)
        case let .createSkill(path):
            guard let project, let client = daemon?.client else { return }
            run {
                let file = try await client.createSkill(project: project.id, path: path)
                self.setDocument(file, path: path)
                self.updateProject(try await client.project(id: project.id))
            }
        case let .openFile(path):
            guard let project, let client = daemon?.client else { return }
            run {
                let file = try await client.read(project: project.id, path: path)
                self.setDocument(file, path: path)
            }
        }
    }

    func restoreLastProject() {
        guard !attemptedProjectRestore else { return }
        attemptedProjectRestore = true
        if let path = UserDefaults.standard.string(forKey: "lastProjectPath"), project == nil {
            loadProject(at: path, mode: .open)
        }
    }

    func initializeProject(at path: String) {
        guard !busy else { return }
        repositoryInitialization = nil
        loadProject(at: path, mode: .initialize)
    }

    private func loadProject(at path: String, mode: ProjectOpeningMode) {
        run {
            if self.daemon?.isRunning != true {
                self.daemon = try await Daemon.start()
                self.stopMonitoringTasks()
                self.stopMonitoringSupervisor()
                self.setGoal(nil)
                self.tasks = []
            }
            guard let client = self.daemon?.client else { throw LocalError.unavailable }
            let routing = try await client.modelRoutingStatus()
            self.routingConfigured = routing.configured
            self.routingProfile = routing.profile ?? .balanced
            let project: ProjectSnapshot
            do {
                switch mode {
                case .open: project = try await client.openProject(at: path)
                case .create: project = try await client.createProject(at: path)
                case .initialize: project = try await client.initializeProject(at: path)
                }
            } catch LocalError.repositoryMissing(let message) where mode == .open {
                self.repositoryInitialization = RepositoryInitialization(path: path, message: message)
                return
            }
            self.updateProject(project)
            UserDefaults.standard.set(project.root, forKey: "lastProjectPath")
            self.setDocument(nil, path: nil)
        }
    }

    func deleteSkill(_ skill: SkillFile) {
        guard skill.path == openPath, let document, let project, let client = daemon?.client else { return }
        run {
            try await client.deleteSkill(project: project.id, path: skill.path, version: document.version)
            self.setDocument(nil, path: nil)
            self.updateProject(try await client.project(id: project.id))
        }
    }

    func refresh() {
        guard let project else { return }
        guard daemon?.isRunning == true, let client = daemon?.client else {
            if !hasChanges { loadProject(at: project.root, mode: .open) }
            return
        }
        run { self.updateProject(try await client.project(id: project.id)) }
    }

    func regenerateAnalysis() {
        guard !busy, let project, let client = daemon?.client else { return }
        regeneratingAnalysis = true
        run {
            defer { self.regeneratingAnalysis = false }
            self.updateProject(try await client.regenerateAnalysis(project: project.id))
        }
    }

    func refreshLocalChanges() {
        guard !busy, let project, let client = daemon?.client else { return }
        localChangesError = nil
        localChangesMessage = nil
        run(reportError: { self.localChangesError = $0 }) {
            try await self.reloadLocalChanges(project.id, using: client)
        }
    }

    func localDiff(_ file: GitLocalFile) async throws -> ChangedFile {
        guard let project, let client = daemon?.client else { throw LocalError.unavailable }
        return try await client.localDiff(project: project.id, file: file)
    }

    func updateLocalChanges(_ action: GitLocalAction, onSuccess: (() -> Void)? = nil) {
        guard !busy, !hasChanges, let project, let client = daemon?.client else { return }
        localChangesError = nil
        localChangesMessage = nil
        run(reportError: { self.localChangesError = $0 }) {
            var failure: Error?
            do {
                try await client.updateLocalChanges(project: project.id, action: action)
                self.localChangesMessage = action.successMessage
                onSuccess?()
            } catch {
                failure = error
            }
            if action.canChangeFiles, let path = self.openPath {
                let updated = try? await client.read(project: project.id, path: path)
                self.setDocument(updated, path: updated == nil ? nil : path)
            }
            do {
                try await self.reloadLocalChanges(project.id, using: client)
            } catch {
                if failure == nil { throw error }
            }
            if let failure { throw failure }
            if self.goal == nil { self.goalError = nil }
        }
    }

    private func reloadLocalChanges(_ id: String, using client: LocalClient) async throws {
        localChanges = try await client.localChanges(project: id)
        localChangesRevision += 1
        updateProject(try await client.project(id: id))
    }

    func save() {
        guard hasChanges, let project, let path = openPath, let document, let client = daemon?.client else { return }
        let update = FileDocument(content: text, version: document.version)
        run {
            let saved = try await client.save(project: project.id, path: path, document: update)
            self.setDocument(saved, path: path)
            do {
                self.updateProject(try await client.project(id: project.id))
            } catch {
                self.errorMessage = "File saved. Git status could not be refreshed. \(error.localizedDescription)"
            }
        }
    }

    func loadAgents() async {
        guard let project, let client = daemon?.client else { return }
        do {
            let options = try await client.agents(project: project.id)
            if !Task.isCancelled, self.project?.id == project.id { agents = options }
        } catch {
            if !Task.isCancelled { goalError = error.localizedDescription }
        }
    }

    func sendSupervisor(id: String, message: String, agent: String, attachments: [SupervisorAttachment]) async -> Bool {
        guard !hasChanges, !supervisorSending, let project, let client = daemon?.client else { return false }
        supervisorSending = true
        supervisorError = nil
        defer { if self.project?.id == project.id { supervisorSending = false } }
        do {
            let state = try await client.sendSupervisor(project: project.id, id: id, message: message, agent: agent,
                                                        attachments: attachments)
            guard self.project?.id == project.id else { return false }
            applySupervisor(state)
            return true
        } catch {
            if self.project?.id == project.id {
                supervisorError = error.localizedDescription
                if let state = try? await client.supervisor(project: project.id), self.project?.id == project.id {
                    applySupervisor(state)
                    if state.messages.contains(where: { $0.id == id }) { return true }
                }
            }
            return false
        }
    }

    private func monitorSupervisor(projectID: String) {
        guard supervisorMonitor == nil, let client = daemon?.client else { return }
        supervisorMonitor = Task { [weak self] in
            while !Task.isCancelled {
                guard let self, self.project?.id == projectID else { return }
                do {
                    let state = try await client.supervisor(project: projectID)
                    guard !Task.isCancelled, self.project?.id == projectID else { return }
                    self.applySupervisor(state)
                    if !self.supervisorSending { self.supervisorError = nil }
                } catch {
                    guard !Task.isCancelled, self.project?.id == projectID else { return }
                    self.supervisorError = error.localizedDescription
                }
                let active = self.supervisor?.pending == true || self.tasks.contains { $0.needsMonitoring }
                do { try await Task.sleep(for: .seconds(active ? 1 : 3)) } catch { return }
            }
        }
    }

    private func stopMonitoringSupervisor() {
        supervisorMonitor?.cancel()
        supervisorMonitor = nil
        supervisor = nil
        supervisorSending = false
        supervisorError = nil
    }

    private func applySupervisor(_ state: SupervisorSnapshot) {
        if let previous = supervisor, previous.messages.count > state.messages.count { return }
        supervisor = state
        for task in state.tasks {
            guard let current = tasks.first(where: { $0.id == task.id }) else {
                updateTask(task)
                continue
            }
            if task.updatedAt >= current.updatedAt && task.state != current.state && !current.needsMonitoring {
                if goal?.id == task.id { setGoal(task) } else { updateTask(task) }
            } else if current.needsMonitoring {
                monitorTask(current)
            }
        }
    }

    func brainstorm(prompt: String, agent: String, execution: ExecutionSettings?, kind: TaskKind) async throws -> [String] {
        guard let project, let client = daemon?.client else { throw LocalError.unavailable }
        return try await client.brainstorm(project: project.id, prompt: prompt, agent: agent, execution: execution, kind: kind)
    }

    func startGoal(prompt: String, agent: String, skill: String?, execution: ExecutionSettings? = nil, clarifications: [Clarification] = [], kind: TaskKind, sourceTaskID: String?, draftID: String? = nil) {
        guard !hasChanges, let project, let client = daemon?.client else { return }
        runGoal {
            let started: GoalInfo
            do {
                started = try await client.startGoal(project: project.id, prompt: prompt, agent: agent, skill: skill,
                                                     execution: execution,
                                                     clarifications: clarifications, kind: kind, sourceTaskID: sourceTaskID, draftID: draftID)
            } catch {
                if let latest = try? await client.project(id: project.id) { self.updateProject(latest) }
                throw error
            }
            self.setGoal(started)
            if started.state == .review { self.applyProposal(try await client.review(goal: started.id)) }
        }
    }

    func createFollowUps(source: GoalInfo, items: [Int], completion: @escaping (String) -> Void) {
        guard let project, project.id == source.projectId, let client = daemon?.client else { return }
        run(reportError: { message in
            if self.goal != nil { self.goalError = message } else { self.errorMessage = message }
        }) {
            let created = try await client.createFollowUps(project: project.id, task: source.id, items: items)
            for task in created { self.updateTask(task) }
            let target = items.count == 1 ? created.first(where: { $0.sourceItem == items[0] }) : created.first
            if let target { completion(target.id) }
        }
    }

    func savePlanned(id: String, prompt: String, agent: String, skill: String?, execution: ExecutionSettings?, completion: @escaping () -> Void) {
        guard let project, let client = daemon?.client else { return }
        runGoal {
            let updated = try await client.savePlanned(project: project.id, task: id, prompt: prompt, agent: agent, skill: skill, execution: execution)
            self.updateTask(updated)
            completion()
        }
    }

    func discardPlanned(_ task: GoalInfo) {
        guard let client = daemon?.client else { return }
        run {
            self.updateTask(try await client.discardPlanned(project: task.projectId, task: task.id))
        }
    }

    func restorePlanned(_ task: GoalInfo) {
        guard let client = daemon?.client else { return }
        run {
            self.updateTask(try await client.restorePlanned(project: task.projectId, task: task.id))
        }
    }

    func blockers(for task: GoalInfo) -> [String] {
        (task.dependsOn ?? []).compactMap { id in
            guard let dependency = tasks.first(where: { $0.id == id }) else { return "Unavailable prerequisite" }
            return dependency.state == .accepted ? nil : "\(dependency.displayTitle) · \(dependency.statusLabel)"
        }
    }

    var readyDrafts: [GoalInfo] {
        tasks.filter { $0.state == .planned && blockers(for: $0).isEmpty }
    }

    func startReadyDrafts(completion: @escaping (String) -> Void) {
        guard !hasChanges, let project, !project.dirty, let client = daemon?.client else { return }
        let drafts = readyDrafts
        guard !drafts.isEmpty else { return }
        run {
            var started: [GoalInfo] = []
            var failures: [String] = []
            for draft in drafts {
                do {
                    let task = try await client.startGoal(project: project.id, prompt: draft.prompt,
                        agent: draft.agentId ?? "codex", skill: draft.skillId, execution: .forAgent(draft.agentId ?? "codex"),
                        clarifications: [], kind: draft.taskKind, sourceTaskID: draft.sourceTaskId, draftID: draft.id)
                    self.updateTask(task)
                    started.append(task)
                } catch {
                    failures.append("\(draft.displayTitle): \(error.localizedDescription)")
                }
            }
            if let first = started.first { completion(first.id) }
            if !failures.isEmpty { throw LocalError.requestFailed(failures.joined(separator: "\n")) }
        }
    }

    func refreshGoalProject() {
        guard let project, let client = daemon?.client else { return }
        runGoal { self.updateProject(try await client.project(id: project.id)) }
    }

    func openTask(_ id: String) {
        guard !busy, let task = tasks.first(where: { $0.id == id }), task.state.isOpen,
              let client = daemon?.client else { return }
        setGoal(task)
        runGoal {
            let latest = try await client.task(project: task.projectId, id: task.id)
            self.mergeGoal(latest)
            if self.goal?.state == .review {
                self.applyProposal(try await client.review(goal: task.id))
            }
        }
    }

    func cancelGoal(_ id: String) {
        guard let task = tasks.first(where: { $0.id == id }), task.state == .running,
              let client = daemon?.client else { return }
        runGoal(taskID: id) {
            let latest = try await client.cancel(goal: id)
            self.mergeGoal(latest)
            if self.goal?.id == id, latest.state == .review, self.proposal == nil {
                self.applyProposal(try await client.review(goal: id))
            }
        }
    }

    func restartGoal(_ id: String) {
        guard let task = tasks.first(where: { $0.id == id }), task.state == .review, !task.checksRunning,
              let client = daemon?.client else { return }
        runGoal(taskID: id) {
            let restarted = try await client.restart(goal: id)
            if self.goal?.id == id {
                self.setGoal(restarted)
            } else {
                self.updateTask(restarted)
            }
        }
    }

    func refreshProposal() {
        guard let goal, goal.state == .review, let client = daemon?.client else { return }
        runGoal {
            self.proposal = nil
            self.applyProposal(try await client.review(goal: goal.id))
        }
    }

    func compareReviews(goalID: String, from: String, revision: String) async throws -> Proposal {
        guard goal?.id == goalID, proposal?.revision == revision, let client = daemon?.client else {
            throw LocalError.requestFailed("Refresh the review before comparing revisions.")
        }
        return try await client.compareReviews(goal: goalID, from: from, revision: revision)
    }

    func acceptProposal(confirmFailedTests: Bool = false) {
        guard let goal, !goal.checksRunning, let proposal, !proposal.files.isEmpty, let client = daemon?.client else { return }
        guard goal.isDevelopment || (proposal.result != nil && proposal.resultError == nil) else { return }
        runGoal {
            let accepted = try await client.accept(goal: goal.id, revision: proposal.revision, confirmFailedTests: confirmFailedTests)
            self.setGoal(accepted)
            guard accepted.isDevelopment else { return }
            do {
                self.updateProject(try await client.project(id: accepted.projectId))
            } catch {
                self.goalError = "Branch created. Git status could not be refreshed. \(error.localizedDescription)"
            }
        }
    }

    func saveReviewDraft(_ draft: ReviewComment) async throws {
        guard !busy, let goal, goal.state == .review, draft.status == .draft,
              draft.revision == proposal?.revision, let client = daemon?.client else {
            throw LocalError.requestFailed("Refresh the review before saving this comment.")
        }
        busy = true
        defer { busy = false }
        mergeGoal(try await client.saveComment(goal: goal.id, comment: draft))
    }

    func removeReviewDraft(_ draft: ReviewComment) {
        guard !busy, let goal, goal.state == .review, let client = daemon?.client else { return }
        runGoal {
            self.mergeGoal(try await client.removeComment(goal: goal.id, id: draft.id))
        }
    }

    func toggleReviewResolution(_ comment: ReviewComment) {
        guard !busy, let goal, goal.state == .review, let client = daemon?.client,
              var updated = reviewComments.first(where: { $0.id == comment.id && $0.status != .draft }) else { return }
        updated.status = updated.status == .resolved ? .sent : .resolved
        runGoal {
            self.mergeGoal(try await client.saveComment(goal: goal.id, comment: updated))
        }
    }

    func reviseProposal(_ generalFeedback: String) {
        guard let goal, !goal.checksRunning, let proposal, let client = daemon?.client else { return }
        let drafts = reviewDrafts
        guard drafts.allSatisfy({ $0.revision == proposal.revision }) else { return }
        let feedback = ReviewComment.feedback(general: generalFeedback, drafts: drafts)
        guard !feedback.isEmpty, feedback.utf8.count <= ReviewComment.maxFeedbackBytes else { return }
        runGoal {
            let revised = try await client.revise(goal: goal.id, revision: proposal.revision, feedback: feedback,
                                                  draftIDs: drafts.map(\.id))
            self.setGoal(revised)
        }
    }

    func buildPreview(command: String? = nil, address: String? = nil) {
        guard !busy, let goal, !goal.checksRunning, let proposal, let client = daemon?.client,
              proposal.previewCommand != nil || command != nil else { return }
        buildingPreview = true
        runGoal {
            defer { self.buildingPreview = false }
            let result = try await client.preview(goal: goal.id, revision: proposal.revision, command: command, address: address)
            self.mergeGoal(result)
        }
    }

    func stopPreview() {
        guard !busy, let goal, let client = daemon?.client else { return }
        runGoal { self.mergeGoal(try await client.stopPreview(goal: goal.id)) }
    }

    func openPreview(_ url: URL) {
        runGoal {
            if url.isFileURL {
                let config = NSWorkspace.OpenConfiguration()
                config.createsNewApplicationInstance = true
                _ = try await NSWorkspace.shared.openApplication(at: url, configuration: config)
            } else if !NSWorkspace.shared.open(url) {
                throw LocalError.requestFailed("Trama could not open the preview in your browser.")
            }
        }
    }

    func discardProposal() {
        guard let goal, !goal.checksRunning, let client = daemon?.client else { return }
        runGoal {
            let discarded = try await client.discard(goal: goal.id)
            self.setGoal(discarded)
        }
    }

    func verifyProposal(command: String) {
        guard !busy, let goal, !goal.checksRunning, let client = daemon?.client else { return }
        verifying = true
        runGoal {
            defer { self.verifying = false }
            let verified = try await client.verify(goal: goal.id, command: command)
            self.goal = verified
            self.updateTask(verified)
            self.proposal = nil
            self.applyProposal(try await client.review(goal: goal.id))
        }
    }

    func saveVerificationProfile(_ profile: VerificationProfile) async throws {
        guard !busy, let project, let client = daemon?.client else { throw LocalError.unavailable }
        busy = true
        defer { busy = false }
        let saved = try await client.saveVerificationProfile(project: project.id, profile: profile)
        self.project?.verificationProfile = saved
    }

    func saveRoutingSettings(_ key: String?, profile: ModelRoutingProfile) async throws {
        guard !busy, let client = daemon?.client else { throw LocalError.unavailable }
        busy = true
        defer { busy = false }
        var previousKey: String?
        if let key {
            guard key.utf8.count <= 4096,
                  key.rangeOfCharacter(from: .whitespacesAndNewlines.union(.controlCharacters)) == nil else {
                throw LocalError.requestFailed("Enter a valid TypeSafe API key.")
            }
            previousKey = TypeSafeCredential.read()
            try TypeSafeCredential.save(key)
        }
        do {
            let status = try await client.saveRoutingSettings(key: key, profile: profile)
            routingConfigured = status.configured
            routingProfile = status.profile ?? .balanced
        } catch {
            if key != nil { try TypeSafeCredential.save(previousKey ?? "") }
            throw error
        }
    }

    func runProfileChecks(checkID: String? = nil) {
        guard !busy, let goal, !goal.checksRunning, let proposal, let client = daemon?.client else { return }
        runGoal {
            let started = try await client.verifyProfile(goal: goal.id, revision: proposal.revision, checkID: checkID)
            self.mergeGoal(started)
        }
    }

    func fetchTask(projectID: String, taskID: String) async throws -> GoalInfo {
        guard let client = daemon?.client else { throw LocalError.unavailable }
        return try await client.task(project: projectID, id: taskID)
    }

    func fetchBranchDiff(projectID: String, branchID: String) async throws -> Proposal {
        guard let client = daemon?.client else { throw LocalError.unavailable }
        return try await client.branchDiff(project: projectID, id: branchID)
    }

    func fetchCommitDiff(projectID: String, hash: String) async throws -> Proposal {
        guard let client = daemon?.client else { throw LocalError.unavailable }
        return try await client.commitDiff(project: projectID, hash: hash)
    }

    func mergeBranch(_ branch: GitProposalBranch) {
        guard !hasChanges, let project, !project.dirty, branch.status == .ready, let client = daemon?.client else { return }
        run {
            let result = try await client.mergeBranch(project: project.id, id: branch.id)
            if let commit = result.commit {
                self.gitMessage = "Merged into \(branch.target) · \(commit.prefix(8))"
            } else {
                self.gitMessage = "The proposal is already merged into \(branch.target)."
            }
            if !result.alreadyMerged { self.setDocument(nil, path: nil) }
            self.updateProject(try await client.project(id: project.id))
        }
    }

    func restoreBranch(_ branch: GitProposalBranch) {
        guard let project, branch.status == .missing, let client = daemon?.client else { return }
        run {
            try await client.restoreBranch(project: project.id, id: branch.id)
            self.gitMessage = "Branch restored from the reviewed commit."
            self.updateProject(try await client.project(id: project.id))
        }
    }

    func newGoal() { setGoal(nil) }

    private func runGoal(taskID: String? = nil, _ operation: @escaping @MainActor () async throws -> Void) {
        guard !busy else { return }
        goalError = nil
        run(reportError: { message in
            if let taskID, self.goal?.id != taskID {
                self.errorMessage = message
            } else {
                self.goalError = message
            }
        }, operation)
    }

    private func run(
        reportError: ((String) -> Void)? = nil,
        _ operation: @escaping @MainActor () async throws -> Void
    ) {
        guard !busy else { return }
        busy = true
        Task {
            defer { busy = false }
            do {
                try await operation()
            } catch {
                if let reportError { reportError(error.localizedDescription) }
                else { errorMessage = error.localizedDescription }
            }
        }
    }

    private func setDocument(_ document: FileDocument?, path: String?) {
        self.document = document
        text = document?.content ?? ""
        openPath = path
    }

    private func updateProject(_ snapshot: ProjectSnapshot) {
        let changedProject = project?.id != snapshot.id
        if changedProject {
            gitMessage = nil
            localChanges = nil
            localChangesError = nil
            localChangesMessage = nil
            stopMonitoringTasks()
            stopMonitoringSupervisor()
            setGoal(nil)
        }
        if project?.files != snapshot.files {
            files = FileNode.tree(snapshot.files)
            skills = snapshot.files.compactMap(SkillFile.init(path:))
        }
        let previous = changedProject ? [:] : Dictionary(uniqueKeysWithValues: tasks.map { ($0.id, $0) })
        project = snapshot
        tasks = snapshot.tasks.map { task in
            if let local = previous[task.id],
               local.updatedAt > task.updatedAt || (local.updatedAt == task.updatedAt && local.state == task.state) {
                return local
            }
            return task
        }
        for task in tasks { monitorTask(task) }
        monitorSupervisor(projectID: snapshot.id)
        if let current = goal, let updated = tasks.first(where: { $0.id == current.id }),
           updated.updatedAt > current.updatedAt || updated.state != current.state {
            if proposal?.revision != updated.revision { proposal = nil }
            goal = updated
        }
    }

    private func setGoal(_ newGoal: GoalInfo?) {
        goal = newGoal
        proposal = nil
        goalError = nil
        if let newGoal { updateTask(newGoal) }
    }

    private func mergeGoal(_ latest: GoalInfo) {
        if let current = tasks.first(where: { $0.id == latest.id }),
           current.updatedAt > latest.updatedAt {
            return
        }
        if goal?.id == latest.id {
            if proposal?.revision != latest.revision { proposal = nil }
            goal = latest
        }
        updateTask(latest)
    }

    private func stopMonitoringTasks() {
        for monitor in goalMonitors.values { monitor.cancel() }
        goalMonitors.removeAll()
    }

    private func monitorTask(_ task: GoalInfo) {
        if !task.needsMonitoring {
            goalMonitors.removeValue(forKey: task.id)?.cancel()
            return
        }
        guard goalMonitors[task.id] == nil, let client = daemon?.client else { return }
        goalMonitors[task.id] = Task { [weak self] in
            while !Task.isCancelled {
                do {
                    try await Task.sleep(for: .seconds(1))
                    let latest = try await client.task(project: task.projectId, id: task.id)
                    guard !Task.isCancelled, let self, self.project?.id == task.projectId else { return }
                    self.mergeGoal(latest)
                    if latest.state != .running {
                        if self.goal?.id == latest.id, latest.state == .review, self.proposal == nil {
                            self.refreshProposal()
                        }
                        if !latest.needsMonitoring { return }
                    }
                } catch {
                    guard !Task.isCancelled, let self, self.project?.id == task.projectId else { return }
                    self.goalMonitors.removeValue(forKey: task.id)
                    if self.goal?.id == task.id { self.goalError = error.localizedDescription }
                    return
                }
            }
        }
    }

    func reloadActivity() {
        goalError = nil
        if let goal { monitorTask(goal) }
    }

    private func applyProposal(_ proposal: Proposal) {
        guard var current = goal else { return }
        if let updatedAt = proposal.updatedAt {
            if updatedAt < current.updatedAt && current.revision != proposal.revision { return }
            if updatedAt >= current.updatedAt {
                current.updatedAt = updatedAt
                current.checkResults = proposal.checkResults
            }
        }
        self.proposal = proposal
        current.revision = proposal.revision
        current.files = proposal.files.map { TaskFile(path: $0.path, status: $0.status) }
        current.localCommands = proposal.localCommands
        current.result = proposal.result
        current.resultError = proposal.resultError
        goal = current
        updateTask(current)
    }

    private func updateTask(_ task: GoalInfo) {
        guard project?.id == task.projectId else { return }
        if let index = tasks.firstIndex(where: { $0.id == task.id }) {
            tasks[index] = task
        } else {
            tasks.insert(task, at: 0)
        }
        monitorTask(task)
    }
}

struct FileNode: Identifiable {
    let name: String
    let path: String
    let children: [FileNode]?
    var id: String { path }

    static func tree(_ paths: [String]) -> [FileNode] {
        nodes(paths.map { $0.split(separator: "/")[...] }, under: "")
    }

    private static func nodes(_ paths: [ArraySlice<Substring>], under parent: String) -> [FileNode] {
        let groups = Dictionary(grouping: paths) { $0.first }
        let entries = groups.compactMap { name, paths -> FileNode? in
            guard let name else { return nil }
            let path = parent.isEmpty ? String(name) : "\(parent)/\(name)"
            let nested = paths.filter { $0.count > 1 }.map { $0.dropFirst() }
            return FileNode(name: String(name), path: path, children: nested.isEmpty ? nil : nodes(nested, under: path))
        }
        return entries.sorted { first, second in
            if (first.children == nil) != (second.children == nil) { return first.children != nil }
            return first.name.localizedStandardCompare(second.name) == .orderedAscending
        }
    }
}
