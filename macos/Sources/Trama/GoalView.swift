import SwiftUI

struct GoalView: View {
    @ObservedObject var workspace: Workspace
    var draft: TaskDraft?
    var openCreatedTask: (String) -> Void = { _ in }
    var closeTask: (() -> Void)?
    var showRepository: (() -> Void)?
    var newTask: (() -> Void)?
    @Environment(\.dismiss) private var dismiss
    @State private var feedback = ""
    @State private var prompt = ""
    @State private var kind: TaskKind = .development
    @State private var sourceTaskID: String?
    @State private var draftID: String?
    @State private var draftTitle: String?
    @State private var confirmDiscard = false
    @State private var confirmFailedTests = false
    @State private var command = ""
    @State private var lastSuggestedTest: String?
    @State private var customPreview = false
    @State private var previewStart = ""
    @State private var previewAddress = ""
    @State private var agentID = "codex"
    @State private var skillID: String?
    @State private var showsModelRouting = false
    @State private var brainstorm = false
    @State private var preparingBrainstorm = false
    @State private var brainstormQuestions: [String]?
    @State private var brainstormAnswers: [String: String] = [:]
    @State private var brainstormError: String?
    @State private var tab: Tab = .summary
    @State private var showsLocalChanges = false
    @State private var showsVerificationProfile = false
    @State private var editingComment: ReviewComment?

    private enum Tab: String, CaseIterable {
        case result = "Result"
        case summary = "Summary"
        case diff = "Diff"
        case comments = "Comments"
        case preview = "Preview"
        case tests = "Tests"
        case activity = "Activity"
    }

    private var taskContent: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack {
                if closeTask != nil {
                    Button("Tasks", systemImage: "chevron.left", action: close)
                        .buttonStyle(TramaButtonStyle.secondary)
                        .disabled(workspace.busy)
                }
                VStack(alignment: .leading, spacing: 4) {
                    Text(workspace.goal?.displayTitle ?? "New task")
                        .font(.headline).lineLimit(2)
                    if let goal = workspace.goal {
                        Label(goal.statusLabel, systemImage: goal.statusIcon)
                            .font(.subheadline).foregroundStyle(TramaTheme.muted)
                        if let repairs = goal.automaticFixes, repairs > 0 {
                            Text("\(repairs) automatic repair(s)").font(.caption).foregroundStyle(TramaTheme.muted)
                        }
                    }
                }
                Spacer()
                if workspace.busy { ProgressView().controlSize(.small) }
                if closeTask == nil {
                    Button("Close", action: close)
                        .buttonStyle(TramaButtonStyle.secondary)
                        .keyboardShortcut(.cancelAction)
                        .disabled(workspace.busy)
                }
            }

            if let error = workspace.goalError {
                Label(error, systemImage: "exclamationmark.triangle")
                    .foregroundStyle(TramaTheme.failure)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let goal = workspace.goal {
                if goal.isDevelopment, goal.state.isOpen, let path = goal.worktreePath {
                    worktreeNotice(goal, path: path)
                }
                switch goal.state {
                case .running: activity(goal)
                case .review: review(goal)
                default: result(goal)
                }
            } else if preparingBrainstorm || brainstormQuestions != nil {
                brainstormForm
            } else {
                form
            }
        }
        .padding(closeTask == nil ? 22 : 16)
        .frame(minWidth: closeTask == nil ? 680 : 0, idealWidth: 760,
               maxWidth: .infinity, minHeight: closeTask == nil ? 500 : 0, idealHeight: 600, maxHeight: .infinity)
        .background(TramaTheme.canvas)
        .interactiveDismissDisabled(workspace.busy)
    }

    private func worktreeNotice(_ goal: GoalInfo, path: String) -> some View {
        HStack(spacing: 12) {
            VStack(alignment: .leading, spacing: 4) {
                Label("Changes are in the task worktree", systemImage: "folder")
                    .font(TramaTheme.emphasis)
                Text("Accept the proposal to a branch, then merge into \(goal.branch) to update the project folder.")
                    .foregroundStyle(TramaTheme.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 10)
            OpenWorktreeButton(path: path)
                .fixedSize()
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(TramaTheme.panel, in: RoundedRectangle(cornerRadius: 6))
    }

    private var lifecycleContent: some View {
        taskContent
        .onAppear {
            if let draft { prepareDraft(draft) }
        }
        .task(id: workspace.goal?.id) {
            if workspace.goal == nil {
                workspace.refreshGoalProject()
                await workspace.loadAgents()
            }
            if workspace.goal?.state == .review && workspace.proposal == nil { workspace.refreshProposal() }
        }
        .task(id: preparingBrainstorm) {
            if preparingBrainstorm { await loadBrainstormQuestions() }
        }
        .onChange(of: workspace.goal?.state) {
            if workspace.goal?.state == .running { feedback = "" }
            if workspace.goal?.state == .review && workspace.proposal == nil { workspace.refreshProposal() }
        }
    }

    private var optionsContent: some View {
        lifecycleContent
        .onChange(of: availableSkills) {
            if !workspace.agents.isEmpty && selectedSkill == nil { skillID = nil }
        }
        .onChange(of: agentID) {
            if !workspace.agents.isEmpty && selectedSkill == nil { skillID = nil }
            brainstormError = nil
        }
        .onChange(of: brainstorm) { brainstormError = nil }
        .onChange(of: kind) { brainstormError = nil }
    }

    private var observedContent: some View {
        optionsContent
        .onChange(of: workspace.goal?.id, initial: true) {
            feedback = ""
            tab = workspace.goal?.isDevelopment == false ? .result : .summary
            if workspace.goal == nil && draftID == nil {
                skillID = nil
            }
            lastSuggestedTest = workspace.goal?.localCommands?.testCommand ?? workspace.tasks.compactMap(\.verification).first?.command
            command = workspace.goal?.verification?.command ?? lastSuggestedTest ?? ""
            customPreview = false
            previewStart = ""
            previewAddress = ""
            if closeTask == nil, workspace.goal != nil { dismiss() }
        }
        .onChange(of: workspace.proposal?.localCommands, initial: true) { previous, current in
            if let current {
                let suggested = current.testCommand ?? workspace.tasks.compactMap(\.verification).first?.command
                if command.isEmpty || command == lastSuggestedTest { command = suggested ?? "" }
                lastSuggestedTest = suggested
            }
            if previewStart.isEmpty || previewStart == suggestedStart(previous) { previewStart = suggestedStart(current) }
            if previewAddress.isEmpty || previewAddress == previous?.runURL { previewAddress = current?.runURL ?? "" }
        }
    }

    var body: some View {
        observedContent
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
        .sheet(item: $editingComment) { draft in
            ReviewCommentEditor(draft: draft, save: workspace.saveReviewDraft)
        }
        .alert("Discard the proposal?", isPresented: $confirmDiscard) {
            Button("Cancel", role: .cancel) {}
            Button("Discard proposal", role: .destructive) { workspace.discardProposal() }
        } message: {
            Text("Trama will delete the temporary worktree, proposed changes and local preview.")
        }
        .alert("Checks require attention", isPresented: $confirmFailedTests) {
            Button("Cancel", role: .cancel) {}
            Button("Accept anyway") { workspace.acceptProposal(confirmFailedTests: true) }
        } message: {
            Text("One or more checks or the independent review for this revision failed or were interrupted.")
        }
    }

    private var form: some View {
        VStack(alignment: .leading, spacing: 10) {
            if let draftTitle { Text(draftTitle).font(TramaTheme.emphasis) }
            Picker("Task type", selection: $kind) {
                ForEach(TaskKind.allCases) { type in
                    Label(type.label, systemImage: type.icon).tag(type)
                }
            }
            .disabled(workspace.busy || draftID != nil)
            Text(kind.description).foregroundStyle(TramaTheme.muted)
            if let sourceTaskID {
                Label("Follow-up to task \(sourceTaskID.prefix(8))", systemImage: "arrow.turn.down.right")
                    .font(TramaTheme.font).foregroundStyle(TramaTheme.muted)
            }
            if workspace.agents.isEmpty && workspace.goalError == nil {
                ProgressView("Finding agents…").controlSize(.small)
            } else if !workspace.agents.isEmpty {
                Picker("Agent", selection: $agentID) {
                    ForEach(workspace.agents) { agent in
                        Text(agent.available ? agent.name : "\(agent.name) (unavailable)").tag(agent.id)
                    }
                }
                .disabled(workspace.busy)
            }
            if !availableSkills.isEmpty {
                Picker("Skill", selection: $skillID) {
                    Text("None").tag(nil as String?)
                    ForEach(availableSkills) { skill in
                        Text(skill.name).tag(Optional(skill.id))
                    }
                }
                .disabled(workspace.busy)
            }
            if execution != nil {
                HStack(alignment: .center, spacing: 10) {
                    Label(workspace.routingConfigured ? "Jev · \(workspace.routingProfile.label)" : "Model routing · Provider defaults",
                          systemImage: "cpu")
                        .foregroundStyle(TramaTheme.muted)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    Button(workspace.routingConfigured ? "Routing…" : "Set up Jev…") { showsModelRouting = true }
                        .buttonStyle(TramaButtonStyle.secondary)
                        .disabled(workspace.busy)
                }
                .font(TramaTheme.font)
            }
            Text("Describe the objective")
                .font(TramaTheme.emphasis)
            TextEditor(text: $prompt)
                .font(TramaTheme.font)
                .frame(minHeight: 100)
                .scrollContentBackground(.hidden)
                .padding(8)
                .background(TramaTheme.editor, in: RoundedRectangle(cornerRadius: 8))
                .overlay { RoundedRectangle(cornerRadius: 8).strokeBorder(TramaTheme.border) }
                .accessibilityLabel("Task objective")
                .disabled(workspace.busy)
            Toggle("Brainstorm", isOn: $brainstorm)
                .toggleStyle(.checkbox)
                .disabled(workspace.busy)
            if brainstorm {
                Text(agentID == "demo"
                     ? "Preview the brainstorm flow with a sample question."
                     : "The agent reviews your objective and can ask up to five questions before starting.")
                    .foregroundStyle(TramaTheme.muted)
            }
            if let brainstormError {
                Label(brainstormError, systemImage: "exclamationmark.triangle")
                    .foregroundStyle(TramaTheme.failure)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Text(agentHelp)
                .foregroundStyle(TramaTheme.muted)
            if workspace.hasChanges {
                Text("Save or discard the current file edits before starting the task.")
                    .foregroundStyle(TramaTheme.muted)
            }
            if workspace.project?.dirty == true {
                Text("Commit or stash the local changes to start from a clean worktree.")
                    .foregroundStyle(TramaTheme.warning)
            }
            if workspace.project?.commits?.isEmpty == true {
                Text("Create the first commit in Local Changes before starting a task.")
                    .foregroundStyle(TramaTheme.warning)
            }
            if !draftBlockers.isEmpty {
                Label("Waiting for: \(draftBlockers.joined(separator: ", "))", systemImage: "link")
                    .foregroundStyle(TramaTheme.warning)
            }
            if prompt.utf8.count > 4096 {
                Text("The objective must fit in 4,096 bytes.")
                    .foregroundStyle(TramaTheme.muted)
            }
            HStack {
                Button("Local Changes", systemImage: "circle.lefthalf.filled") { showsLocalChanges = true }
                    .buttonStyle(TramaButtonStyle.secondary)
                    .disabled(workspace.busy)
                Spacer()
                if let draftID {
                    Button("Save draft") {
                        workspace.savePlanned(id: draftID, prompt: prompt, agent: agentID, skill: selectedSkill?.id, execution: execution) { dismiss() }
                    }
                    .buttonStyle(TramaButtonStyle.secondary)
                    .disabled(workspace.busy || !validObjective)
                }
                Button(brainstorm ? "Generate questions" : "Start task") {
                    if brainstorm {
                        brainstormError = nil
                        preparingBrainstorm = true
                    } else {
                        workspace.startGoal(prompt: prompt, agent: agentID, skill: selectedSkill?.id, execution: execution,
                                            kind: kind, sourceTaskID: sourceTaskID, draftID: draftID)
                    }
                }
                .buttonStyle(TramaButtonStyle.primary)
                .disabled(!canStartGoal)
            }
        }
    }

    private var brainstormForm: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Brainstorm").font(TramaTheme.emphasis)
            Label(kind.label, systemImage: kind.icon).foregroundStyle(TramaTheme.muted)
            Text(prompt).lineLimit(3).textSelection(.enabled).foregroundStyle(TramaTheme.muted)
            if let questions = brainstormQuestions {
                if questions.isEmpty {
                    Text("The agent has no questions about this objective.")
                    Spacer()
                } else {
                    Text("Answer any questions that help clarify the objective.")
                        .foregroundStyle(TramaTheme.muted)
                    ScrollView {
                        VStack(alignment: .leading, spacing: 16) {
                            ForEach(questions, id: \.self) { question in
                                let answer = Binding(
                                    get: { brainstormAnswers[question, default: ""] },
                                    set: { brainstormAnswers[question] = $0 }
                                )
                                VStack(alignment: .leading, spacing: 6) {
                                    Text(verbatim: question)
                                    TextField("Answer", text: answer, axis: .vertical)
                                        .textFieldStyle(.roundedBorder)
                                        .lineLimit(2...5)
                                        .accessibilityLabel(Text(verbatim: question))
                                    if answer.wrappedValue.utf8.count > Clarification.maxAnswerBytes {
                                        Text("Each answer must fit in 4,096 bytes.")
                                            .foregroundStyle(TramaTheme.warning)
                                    }
                                }
                            }
                        }
                        .padding(.trailing, 8)
                    }
                    .disabled(workspace.busy)
                }
            } else {
                ProgressView("Analyzing the objective…").controlSize(.small)
                Spacer()
            }
            HStack {
                Button("Back to objective") { resetBrainstorm() }
                    .buttonStyle(TramaButtonStyle.secondary)
                    .disabled(workspace.busy)
                Spacer()
                if let questions = brainstormQuestions {
                    Button("Start task") {
                        let context = questions.compactMap { question -> Clarification? in
                            guard let answer = brainstormAnswers[question]?.trimmingCharacters(in: .whitespacesAndNewlines),
                                  !answer.isEmpty else { return nil }
                            return Clarification(question: question, answer: answer)
                        }
                        workspace.startGoal(prompt: prompt, agent: agentID, skill: selectedSkill?.id,
                                            execution: execution, clarifications: context, kind: kind, sourceTaskID: sourceTaskID, draftID: draftID)
                    }
                    .buttonStyle(TramaButtonStyle.primary)
                    .disabled(!canStartGoal || brainstormAnswers.values.contains { $0.utf8.count > Clarification.maxAnswerBytes })
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func loadBrainstormQuestions() async {
        do {
            let questions = try await workspace.brainstorm(prompt: prompt, agent: agentID, execution: execution, kind: kind)
            guard !Task.isCancelled else { return }
            brainstormQuestions = questions
        } catch {
            guard !Task.isCancelled else { return }
            brainstormError = error.localizedDescription
        }
        preparingBrainstorm = false
    }

    private func resetBrainstorm() {
        preparingBrainstorm = false
        brainstormQuestions = nil
        brainstormAnswers = [:]
        brainstormError = nil
    }

    private func prepareDraft(_ draft: TaskDraft) {
        draftID = draft.id
        draftTitle = draft.title
        kind = draft.kind
        prompt = draft.prompt
        sourceTaskID = draft.sourceTaskID
        agentID = draft.agentID ?? "codex"
        skillID = draft.skillID
        brainstorm = false
        resetBrainstorm()
    }

    private var canStartGoal: Bool {
        !workspace.busy && !workspace.hasChanges && workspace.project?.dirty != true &&
        workspace.project?.commits?.isEmpty != true &&
        selectedAgent?.available == true && validObjective && draftBlockers.isEmpty
    }

    private var validObjective: Bool {
        prompt.utf8.count <= 4096 && !prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    private var draftBlockers: [String] {
        guard let draftID, let task = workspace.tasks.first(where: { $0.id == draftID }) else { return [] }
        return workspace.blockers(for: task)
    }

    private var selectedAgent: AgentOption? { workspace.agents.first { $0.id == agentID } }
    private var availableSkills: [SkillOption] {
        (selectedAgent?.skills ?? []).filter { kind == .development || agentID != "codex" || $0.id != "review-go-changes" }
    }
    private var selectedSkill: SkillOption? { availableSkills.first { $0.id == skillID } }
    private var execution: ExecutionSettings? {
        ExecutionSettings.forAgent(agentID)
    }

    private var agentHelp: String {
        if let message = selectedAgent?.message { return message }
        if kind != .development {
            return agentID == "demo" ? "The demo agent produces a sample result for this task type."
                : "The agent inspects a private Git worktree. Approved results are saved in the project’s task history."
        }
        if agentID == "demo" { return "The demo agent writes the objective to a Markdown file in the temporary worktree." }
        let name = selectedAgent?.name ?? "The agent"
        return "\(name) uses your CLI session and works in a temporary Git worktree. You can review its changes before accepting them."
    }

    private func activity(_ goal: GoalInfo) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(goal.prompt).font(TramaTheme.emphasis).lineLimit(4).textSelection(.enabled)
            HStack(spacing: 12) {
                Label(goal.taskKind.label, systemImage: goal.taskKind.icon)
                Label("\(goal.agentName) · \(goal.branch)", systemImage: "arrow.triangle.branch")
                if let skill = goal.skillName { Label(skill, systemImage: "sparkles") }
                if let model = goal.activity?.last(where: { $0.kind == "status" && $0.model != nil })?.model {
                    Text(model)
                } else if let model = goal.activity?.last(where: { $0.kind == "routing" && $0.message.contains("Primary agent") })?.requestedModel {
                    Text("\(model) (requested)")
                } else if let model = goal.execution?.primary.model, !model.isEmpty {
                    Text("\(model) (requested)")
                }
            }
            .font(TramaTheme.font).foregroundStyle(TramaTheme.muted)
            if goal.agentId == "claude" { ClaudeActivityStatus(goal: goal) }
            GoalActivityView(events: goal.activity ?? [], followsLatest: true)
            HStack {
                if workspace.goalError != nil {
                    Button("Refresh activity") { workspace.reloadActivity() }
                        .buttonStyle(TramaButtonStyle.secondary)
                }
                Spacer()
                Button(goal.stopRequested == true ? "Stopping…" : "Stop", role: .destructive) {
                    workspace.cancelGoal(goal.id)
                }
                .disabled(workspace.busy || goal.stopRequested == true)
            }
        }
    }

    private func review(_ goal: GoalInfo) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            let overlapping = workspace.overlappingFiles(for: goal)
            if !overlapping.isEmpty {
                Label("\(overlapping.count) file(s) also changed in other proposals", systemImage: "exclamationmark.triangle")
                    .foregroundStyle(TramaTheme.warning)
                    .help(overlapping.joined(separator: "\n"))
            }
            Picker("Review section", selection: $tab) {
                ForEach(reviewTabs(goal), id: \.self) {
                    Text($0.rawValue).tag($0)
                }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            Group {
                switch tab {
                case .result:
                    if workspace.proposal == nil && workspace.busy {
                        ProgressView("Loading result…")
                    } else {
                        ScrollView { TaskResultView(task: goal) }
                    }
                case .summary:
                    ScrollView { TaskDetails(task: goal, showsWorktreeAction: !goal.isDevelopment) }
                case .diff:
                    if let proposal = workspace.proposal {
                        ReviewRevisionDiffView(
                            goal: goal, proposal: proposal,
                            review: DiffReviewActions(
                                drafts: workspace.reviewDrafts.filter { $0.revision == proposal.revision },
                                comment: { path, location in
                                    editComment(path: path, location: location, revision: proposal.revision)
                                }
                            ),
                            loadComparison: { from in
                                try await workspace.compareReviews(goalID: goal.id, from: from, revision: proposal.revision)
                            }
                        )
                        .id(proposal.revision)
                        .disabled(workspace.busy)
                    } else if workspace.busy {
                        ProgressView("Loading diff…")
                    } else {
                        ContentUnavailableView("Diff not loaded", systemImage: "doc.text.magnifyingglass")
                    }
                case .comments:
                    ReviewCommentsView(
                        comments: workspace.reviewComments,
                        revision: workspace.proposal?.revision,
                        edit: { editingComment = $0 },
                        remove: workspace.removeReviewDraft,
                        toggleResolution: workspace.toggleReviewResolution
                    )
                    .disabled(workspace.busy)
                case .tests:
                    tests(goal)
                case .preview:
                    preview(goal)
                case .activity:
                    GoalActivityView(events: goal.activity ?? [])
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)

            reviewFeedback

            HStack {
                Button(goal.isDevelopment ? "Refresh diff" : "Refresh result", systemImage: "arrow.clockwise") { workspace.refreshProposal() }
                    .buttonStyle(TramaButtonStyle.secondary)
                    .disabled(workspace.busy)
                Button(goal.outcome == "interrupted" ? "Resume" : "Restart", systemImage: "arrow.clockwise") { workspace.restartGoal(goal.id) }
                    .buttonStyle(TramaButtonStyle.secondary)
                    .disabled(workspace.busy || goal.checksRunning)
                    .help("Continue the objective and feedback in this worktree")
                Spacer()
                Button("Discard proposal", role: .destructive) { confirmDiscard = true }
                    .disabled(workspace.busy || goal.checksRunning)
                Button(goal.isDevelopment ? "Accept to branch" : "Approve result") {
                    if goal.hasFailedChecks(revision: workspace.proposal?.revision) {
                        confirmFailedTests = true
                    } else {
                        workspace.acceptProposal()
                    }
                }
                    .buttonStyle(TramaButtonStyle.primary)
                    .disabled(workspace.busy || goal.checksRunning || !canAccept(goal))
            }
        }
    }

    private func reviewTabs(_ goal: GoalInfo) -> [Tab] {
        let sections: [Tab] = goal.isDevelopment ? [.summary, .diff, .comments, .preview, .tests, .activity]
            : [.result, .summary, .diff, .comments, .activity]
        return sections.filter { $0 != .activity || goal.activity?.isEmpty == false }
    }

    private func canAccept(_ goal: GoalInfo) -> Bool {
        guard let proposal = workspace.proposal else { return false }
        if goal.isDevelopment { return !proposal.files.isEmpty }
        return proposal.result != nil && proposal.resultError == nil
    }

    private var reviewFeedback: some View {
        let drafts = workspace.reviewDrafts
        let message = ReviewComment.feedback(general: feedback, drafts: drafts)
        let exceedsLimit = message.utf8.count > ReviewComment.maxFeedbackBytes
        let outdated = workspace.proposal.map { proposal in
            drafts.contains { $0.revision != proposal.revision }
        } ?? false

        return VStack(alignment: .leading, spacing: 5) {
            HStack {
                TextField("What should the agent change?", text: $feedback, axis: .vertical)
                    .lineLimit(1...4)
                    .textFieldStyle(.roundedBorder)
                    .disabled(workspace.busy)
                if !drafts.isEmpty {
                    Button(drafts.count == 1 ? "1 draft comment" : "\(drafts.count) draft comments") {
                        tab = .comments
                    }
                    .buttonStyle(.borderless)
                }
                Button("Request changes") { workspace.reviseProposal(feedback) }
                    .disabled(workspace.busy || workspace.goal?.checksRunning == true || workspace.proposal == nil || outdated || exceedsLimit || message.isEmpty)
            }
            if outdated {
                Text("Remove drafts on the older diff before sending feedback.")
                    .foregroundStyle(TramaTheme.warning)
            } else if exceedsLimit {
                Text("Feedback and draft comments together must fit in 4,096 bytes.")
                    .foregroundStyle(TramaTheme.warning)
            }
        }
    }

    private func editComment(path: String, location: DiffLocation, revision: String) {
        editingComment = workspace.reviewDrafts.first {
            $0.revision == revision && $0.path == path && $0.location == location
        } ?? ReviewComment(revision: revision, path: path, location: location)
    }

    @ViewBuilder
    private func preview(_ goal: GoalInfo) -> some View {
        if let proposal = workspace.proposal {
            let build = goal.build.flatMap { $0.revision == proposal.revision ? $0 : nil }
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    Text("Local preview").font(TramaTheme.emphasis)
                    Text("Try this revision before accepting it. Trama uses a temporary copy of the reviewed files.")
                        .foregroundStyle(TramaTheme.muted)
                    if let detected = proposal.previewCommand {
                        Text(verbatim: detected).font(TramaTheme.mono).textSelection(.enabled)
                        if detected.contains("$TRAMA_PORT") {
                            Text("Trama chooses an available loopback port for this preview.")
                                .foregroundStyle(TramaTheme.muted)
                        }
                        Button(workspace.buildingPreview ? "Preparing preview…" : "Prepare preview") {
                            workspace.buildPreview()
                        }
                        .buttonStyle(TramaButtonStyle.secondary)
                        .disabled(workspace.busy || goal.checksRunning)
                        DisclosureGroup("Custom server command", isExpanded: $customPreview) { customServerForm }
                    } else {
                        Text("Enter the command that starts this project's web server and its local HTTP address.")
                            .foregroundStyle(TramaTheme.muted)
                        customServerForm
                    }
                    if !workspace.buildingPreview, let build {
                        Text(build.status == .passed ? (goal.previewURL == nil ? "Previous preview build passed" : "Preview ready") : build.status.label)
                            .foregroundStyle(build.status == .passed ? TramaTheme.success : TramaTheme.failure)
                        if build.status == .passed, let url = goal.previewURL {
                            if !url.isFileURL {
                                Text(url.absoluteString).textSelection(.enabled).foregroundStyle(TramaTheme.muted)
                            }
                            HStack {
                                Button(url.isFileURL ? "Launch app" : "Open in browser") { workspace.openPreview(url) }
                                    .buttonStyle(TramaButtonStyle.primary)
                                if !url.isFileURL {
                                    Button("Stop preview") { workspace.stopPreview() }
                                        .buttonStyle(TramaButtonStyle.secondary)
                                }
                            }
                            .disabled(workspace.busy)
                        }
                        if let output = build.output, !output.isEmpty {
                            if build.status == .passed {
                                DisclosureGroup("Preview log") {
                                    Text(verbatim: output).font(TramaTheme.mono).textSelection(.enabled)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                }
                            } else {
                                Text(verbatim: output).font(TramaTheme.mono).textSelection(.enabled)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                            }
                        }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .projectCard()
                if let commands = proposal.localCommands, !commands.isEmpty {
                    LocalCommandDetails(commands: commands).projectCard()
                }
            }
        } else if workspace.busy {
            ProgressView("Loading preview options…")
        } else {
            ContentUnavailableView("Refresh the diff to check for a preview", systemImage: "arrow.clockwise")
        }
    }

    private func suggestedStart(_ commands: LocalCommands?) -> String {
        guard let run = commands?.runCommand else { return "" }
        if let setup = commands?.setupCommand { return "(\(setup)) && (\(run))" }
        return run
    }

    private var customServerForm: some View {
        VStack(alignment: .leading, spacing: 8) {
            TextField("Start command, e.g. go run .", text: $previewStart)
                .textFieldStyle(.roundedBorder)
                .accessibilityLabel("Preview start command")
            TextField("http://127.0.0.1:8080/", text: $previewAddress)
                .textFieldStyle(.roundedBorder)
                .accessibilityLabel("Preview URL")
            Button(workspace.buildingPreview ? "Starting server…" : "Start server") {
                workspace.buildPreview(command: previewStart, address: previewAddress)
            }
            .buttonStyle(TramaButtonStyle.secondary)
            .disabled(previewStart.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
                      previewStart.utf8.count > 4096 || previewAddress.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
        }
        .disabled(workspace.busy || workspace.goal?.checksRunning == true)
    }

    private func tests(_ goal: GoalInfo) -> some View {
        let canRun = !workspace.busy && !goal.checksRunning && workspace.proposal != nil
        return ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                VerificationProfilePanel(profile: workspace.project?.verificationProfile, results: goal.checkResults ?? [],
                                         revision: goal.revision, canRun: canRun, busy: workspace.busy,
                                         edit: { showsVerificationProfile = true }, run: { workspace.runProfileChecks(checkID: $0) })
                VStack(alignment: .leading, spacing: 12) {
                    Text("Custom test command").font(TramaTheme.emphasis)
                    if let detected = workspace.proposal?.localCommands?.testCommand {
                        HStack {
                            Text("Detected test: \(detected)").foregroundStyle(TramaTheme.muted).textSelection(.enabled)
                            if command != detected {
                                Button("Use detected command") { command = detected }.disabled(!canRun)
                            }
                        }
                    }
                    HStack {
                        TextField("e.g. go test ./...", text: $command)
                            .textFieldStyle(.roundedBorder)
                            .font(TramaTheme.font)
                            .disabled(!canRun)
                            .accessibilityLabel("Test command")
                        Button(workspace.verifying ? "Running tests…" : "Run") { workspace.verifyProposal(command: command) }
                            .buttonStyle(TramaButtonStyle.secondary)
                            .disabled(!canRun || command.utf8.count > 4096 ||
                                      command.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    }
                    if goal.verification != nil {
                        VerificationDetails(verification: goal.verification, revision: goal.revision)
                    }
                }
                .projectCard()
            }
        }
    }

    private func result(_ goal: GoalInfo) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            if goal.state == .accepted && !goal.isDevelopment {
                Label("Result approved", systemImage: "checkmark.circle")
                    .font(TramaTheme.emphasis).foregroundStyle(TramaTheme.success)
                ScrollView {
                    TaskResultView(task: goal, followUps: workspace.tasks,
                                   createFollowUps: { items in
                                       workspace.createFollowUps(source: goal, items: items, completion: navigateToTask)
                                   }, openTask: navigateToTask)
                    .disabled(workspace.busy)
                }
            } else if goal.state == .queued, let branch = goal.proposalBranch {
                Label("Branch ready to merge", systemImage: "arrow.triangle.branch").font(TramaTheme.emphasis)
                Text("\(branch) → \(goal.branch)")
                    .font(TramaTheme.font).textSelection(.enabled)
                Text("Merge this branch to apply the files to the project folder.")
                    .foregroundStyle(TramaTheme.muted)
                if let commit = goal.commit { Text(commit).font(TramaTheme.font).textSelection(.enabled) }
                Button("Show branch in repository") {
                    if let showRepository { showRepository() } else { dismiss() }
                }.buttonStyle(TramaButtonStyle.primary)
            } else if let commit = goal.mergeCommit ?? goal.commit {
                Label("Proposal merged into \(goal.branch)", systemImage: "checkmark.circle")
                    .font(TramaTheme.emphasis)
                    .foregroundStyle(TramaTheme.success)
                Text(commit)
                    .font(TramaTheme.font)
                    .textSelection(.enabled)
            } else {
                Label("Proposal discarded", systemImage: "trash")
                    .font(TramaTheme.emphasis)
            }
            if let warning = goal.warning {
                Label(warning, systemImage: "exclamationmark.triangle")
                    .foregroundStyle(TramaTheme.warning)
            }
            Spacer()
            Button("New task") {
                if let newTask {
                    newTask()
                    return
                }
                prompt = ""
                kind = .development
                sourceTaskID = nil
                draftID = nil
                draftTitle = nil
                brainstorm = false
                resetBrainstorm()
                workspace.newGoal()
            }
            .buttonStyle(TramaButtonStyle.secondary)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func navigateToTask(_ id: String) {
        workspace.newGoal()
        openCreatedTask(id)
        if closeTask == nil { dismiss() }
    }

    private func close() {
        if let closeTask { closeTask() } else { dismiss() }
    }
}
