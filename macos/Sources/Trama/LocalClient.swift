import CFNetwork
import Foundation

struct GitCommit: Decodable {
    let hash: String
    let author: String
    let date: String
    let subject: String
}

struct ProjectSnapshot: Decodable {
    let id: String
    let root: String
    let branch: String
    let dirty: Bool
    let files: [String]
    let commits: [GitCommit]?
    let proposals: [GitProposalBranch]?
    let analysis: ProjectAnalysis?
    let localCommands: LocalCommands?
    let tasks: [GoalInfo]
    let warnings: [String]?
    var verificationProfile: VerificationProfile?
    let suggestedChecks: [ProfileCheck]?
}

struct LocalCommands: Decodable, Equatable {
    let setupCommand: String?
    let runCommand: String?
    let runURL: String?
    let testCommand: String?

    var isEmpty: Bool { setupCommand == nil && runCommand == nil && runURL == nil && testCommand == nil }
}

struct GitProposalBranch: Decodable, Identifiable {
    enum Status: String, Decodable {
        case ready, otherBranch, missing, changed, targetMissing, merged

        var label: String {
            switch self {
            case .ready: "Ready to merge"
            case .otherBranch: "Check out the target branch"
            case .missing: "Branch needs restoring"
            case .changed: "Branch changed after review"
            case .targetMissing: "Target branch missing"
            case .merged: "Merged"
            }
        }
    }

    let id: String
    let branch: String
    let target: String
    let commit: String
    let status: Status
}

struct PullRequestDraft: Codable {
    let repository: String
    let commit: String
    var title: String
    var body: String
}

struct GitMergeResult: Decodable {
    let commit: String?
    let alreadyMerged: Bool
}

struct ProjectAnalysis: Decodable {
    let path: String
    let markdown: String
}

enum GitChangeArea: String, CaseIterable, Decodable {
    case staged, unstaged, untracked

    var title: String { rawValue.capitalized }
}

struct GitLocalFile: Decodable, Hashable, Identifiable {
    let path: String
    let area: GitChangeArea
    let status: String
    var id: Self { self }
}

struct GitStash: Decodable, Identifiable {
    let commit: String
    let ref: String
    let subject: String
    var id: String { ref }
}

struct GitLocalChanges: Decodable {
    let files: [GitLocalFile]
    let stashes: [GitStash]
    let dirty: Bool
    let hasHead: Bool
    let hasStaged: Bool
    let inProgress: Bool
    let hiddenPaths: Bool
}

enum GitLocalAction {
    case stage(String), unstage(String), stageAll, commit(String), stash, applyStash(String)

    var body: [String: String] {
        switch self {
        case let .stage(path): ["action": "stage", "path": path]
        case let .unstage(path): ["action": "unstage", "path": path]
        case .stageAll: ["action": "stageAll"]
        case let .commit(message): ["action": "commit", "message": message]
        case .stash: ["action": "stash"]
        case let .applyStash(commit): ["action": "applyStash", "stash": commit]
        }
    }

    var canChangeFiles: Bool {
        switch self {
        case .commit, .stash, .applyStash: true
        case .stage, .unstage, .stageAll: false
        }
    }

    var successMessage: String? {
        switch self {
        case .commit: "Commit created."
        case .stash: "Stash saved."
        case .applyStash: "Stash applied. The saved copy is still available."
        case .stage, .unstage, .stageAll: nil
        }
    }
}

struct FileDocument: Codable {
    let content: String
    let version: String
}

enum LocalError: LocalizedError {
    case missingDaemon
    case startupFailed
    case unavailable
    case requestFailed(String)
    case repositoryMissing(String)

    var errorDescription: String? {
        switch self {
        case .missingDaemon: "The tramad service is missing from the Trama app bundle."
        case .startupFailed: "The Trama service could not start."
        case .unavailable: "The local service is unavailable. Reopen the project to retry."
        case let .requestFailed(message), let .repositoryMissing(message): message
        }
    }
}

struct LocalClient {
    let port: Int
    let token: String

    private let session: URLSession = {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.timeoutIntervalForRequest = 30
        configuration.connectionProxyDictionary = [kCFNetworkProxiesHTTPEnable as String: false]
        return URLSession(configuration: configuration)
    }()

    func openProject(at path: String) async throws -> ProjectSnapshot {
        try await request("POST", "/v1/projects/open", body: JSONEncoder().encode(["path": path]))
    }

    func createProject(at path: String) async throws -> ProjectSnapshot {
        try await request("POST", "/v1/projects/create", body: JSONEncoder().encode(["path": path]))
    }

    func initializeProject(at path: String) async throws -> ProjectSnapshot {
        try await request("POST", "/v1/projects/initialize", body: JSONEncoder().encode(["path": path]))
    }

    func project(id: String) async throws -> ProjectSnapshot {
        try await request("GET", "/v1/projects/\(id)")
    }

    func regenerateAnalysis(project id: String) async throws -> ProjectSnapshot {
        try await request("POST", "/v1/projects/\(id)/analysis")
    }

    func localChanges(project: String) async throws -> GitLocalChanges {
        try await request("GET", "/v1/projects/\(project)/changes")
    }

    func localDiff(project: String, file: GitLocalFile) async throws -> ChangedFile {
        try await request("GET", "/v1/projects/\(project)/changes/diff", queryItems: [
            URLQueryItem(name: "path", value: file.path),
            URLQueryItem(name: "area", value: file.area.rawValue),
        ])
    }

    func updateLocalChanges(project: String, action: GitLocalAction) async throws {
        let _: EmptyResponse = try await request(
            "POST", "/v1/projects/\(project)/changes", body: JSONEncoder().encode(action.body)
        )
    }

    func read(project: String, path: String) async throws -> FileDocument {
        try await request("GET", "/v1/projects/\(project)/files", filePath: path)
    }

    func createSkill(project: String, path: String) async throws -> FileDocument {
        try await request("POST", "/v1/projects/\(project)/skills", filePath: path)
    }

    func deleteSkill(project: String, path: String, version: String) async throws {
        let _: EmptyResponse = try await request(
            "DELETE", "/v1/projects/\(project)/skills", filePath: path,
            body: JSONEncoder().encode(["version": version])
        )
    }

    func save(project: String, path: String, document: FileDocument) async throws -> FileDocument {
        try await request(
            "PUT", "/v1/projects/\(project)/files", filePath: path,
            body: JSONEncoder().encode(document)
        )
    }

    func agents(project: String) async throws -> [AgentOption] {
        try await request("GET", "/v1/agents", queryItems: [URLQueryItem(name: "projectId", value: project)])
    }

    func supervisor(project: String) async throws -> SupervisorSnapshot {
        try await request("GET", "/v1/projects/\(project)/supervisor")
    }

    func sendSupervisor(project: String, id: String, message: String, agent: String,
                        attachments: [SupervisorAttachment]) async throws -> SupervisorSnapshot {
        struct Parameters: Encodable {
            let id: String
            let message: String
            let agentId: String
            let attachments: [SupervisorAttachment]
        }
        return try await request("POST", "/v1/projects/\(project)/supervisor",
                          body: JSONEncoder().encode(Parameters(id: id, message: message, agentId: agent,
                                                               attachments: attachments)))
    }

    func brainstorm(project: String, prompt: String, agent: String, execution: ExecutionSettings?, kind: TaskKind) async throws -> [String] {
        let body = try JSONEncoder().encode(BrainstormRequest(prompt: prompt, agentId: agent, execution: execution, kind: kind))
        return try await request("POST", "/v1/projects/\(project)/brainstorm", body: body, timeout: 100)
    }

    func startGoal(project: String, prompt: String, agent: String, skill: String?, execution: ExecutionSettings?, clarifications: [Clarification], kind: TaskKind, sourceTaskID: String?, draftID: String?) async throws -> GoalInfo {
        let parameters = StartGoalRequest(projectId: project, prompt: prompt, agentId: agent, skillId: skill,
                                          execution: execution,
                                          clarifications: clarifications.isEmpty ? nil : clarifications,
                                          kind: kind, sourceTaskId: sourceTaskID, draftId: draftID)
        let body = try JSONEncoder().encode(parameters)
        return try await request("POST", "/v1/goals", body: body)
    }

    func createFollowUps(project: String, task: String, items: [Int]) async throws -> [GoalInfo] {
        try await request("POST", "/v1/projects/\(project)/tasks/\(task)/follow-ups", body: JSONEncoder().encode(["items": items]))
    }

    func savePlanned(project: String, task: String, prompt: String, agent: String, skill: String?, execution: ExecutionSettings?) async throws -> GoalInfo {
        struct DraftRequest: Encodable {
            let prompt: String
            let agentId: String
            let skillId: String?
            let execution: ExecutionSettings?
        }
        let body = try JSONEncoder().encode(DraftRequest(prompt: prompt, agentId: agent, skillId: skill, execution: execution))
        return try await request("PUT", "/v1/projects/\(project)/tasks/\(task)/draft", body: body)
    }

    func discardPlanned(project: String, task: String) async throws -> GoalInfo {
        try await request("DELETE", "/v1/projects/\(project)/tasks/\(task)/draft")
    }

    func restorePlanned(project: String, task: String) async throws -> GoalInfo {
        try await request("POST", "/v1/projects/\(project)/tasks/\(task)/draft/restore")
    }

    func cancel(goal: String) async throws -> GoalInfo {
        try await request("POST", "/v1/goals/\(goal)/cancel")
    }

    func restart(goal: String) async throws -> GoalInfo {
        try await request("POST", "/v1/goals/\(goal)/restart")
    }

    func review(goal: String) async throws -> Proposal {
        try await request("GET", "/v1/goals/\(goal)/diff")
    }

    func compareReviews(goal: String, from: String, revision: String) async throws -> Proposal {
        try await request("GET", "/v1/goals/\(goal)/comparison", queryItems: [
            URLQueryItem(name: "from", value: from),
            URLQueryItem(name: "revision", value: revision)
        ])
    }

    func accept(goal: String, revision: String, confirmFailedTests: Bool) async throws -> GoalInfo {
        let body = try JSONEncoder().encode(AcceptRequest(revision: revision, confirmFailedTests: confirmFailedTests))
        return try await request("POST", "/v1/goals/\(goal)/accept", body: body)
    }

    func revise(goal: String, revision: String, feedback: String, draftIDs: [UUID]) async throws -> GoalInfo {
        struct RevisionRequest: Encodable {
            let revision: String
            let feedback: String
            let draftIds: [UUID]
        }
        let body = try JSONEncoder().encode(RevisionRequest(revision: revision, feedback: feedback, draftIds: draftIDs))
        return try await request("POST", "/v1/goals/\(goal)/revise", body: body)
    }

    func saveComment(goal: String, comment: ReviewComment) async throws -> GoalInfo {
        try await request("PUT", "/v1/goals/\(goal)/comments/\(comment.id.uuidString)", body: JSONEncoder().encode(comment))
    }

    func removeComment(goal: String, id: UUID) async throws -> GoalInfo {
        try await request("DELETE", "/v1/goals/\(goal)/comments/\(id.uuidString)")
    }

    func preview(goal: String, revision: String, command: String? = nil, address: String? = nil) async throws -> GoalInfo {
        var parameters = ["revision": revision]
        parameters["command"] = command
        parameters["url"] = address
        let body = try JSONEncoder().encode(parameters)
        return try await request("POST", "/v1/goals/\(goal)/preview", body: body, timeout: 115)
    }

    func stopPreview(goal: String) async throws -> GoalInfo {
        try await request("DELETE", "/v1/goals/\(goal)/preview")
    }

    func discard(goal: String) async throws -> GoalInfo {
        try await request("POST", "/v1/goals/\(goal)/discard")
    }

    func verify(goal: String, command: String) async throws -> GoalInfo {
        let body = try JSONEncoder().encode(["command": command])
        return try await request("POST", "/v1/goals/\(goal)/verify", body: body, timeout: 115)
    }

    func saveVerificationProfile(project: String, profile: VerificationProfile) async throws -> VerificationProfile {
        try await request("PUT", "/v1/projects/\(project)/verification-profile", body: JSONEncoder().encode(profile))
    }

    func modelRoutingStatus() async throws -> ModelRoutingStatus {
        try await request("GET", "/v1/model-routing")
    }

    func saveRoutingSettings(key: String?, profile: ModelRoutingProfile) async throws -> ModelRoutingStatus {
        var parameters = ["profile": profile.rawValue]
        parameters["apiKey"] = key
        return try await request("PUT", "/v1/model-routing", body: JSONEncoder().encode(parameters))
    }

    func verifyProfile(goal: String, revision: String, checkID: String?) async throws -> GoalInfo {
        var parameters = ["revision": revision]
        parameters["checkId"] = checkID
        return try await request("POST", "/v1/goals/\(goal)/verify-profile", body: JSONEncoder().encode(parameters))
    }

    func task(project: String, id: String) async throws -> GoalInfo {
        try await request("GET", "/v1/projects/\(project)/tasks/\(id)")
    }

    func branchDiff(project: String, id: String) async throws -> Proposal {
        try await request("GET", "/v1/projects/\(project)/proposals/\(id)/diff")
    }

    func commitDiff(project: String, hash: String) async throws -> Proposal {
        try await request("GET", "/v1/projects/\(project)/commits/\(hash)/diff")
    }

    func pullRequestDraft(project: String, id: String) async throws -> PullRequestDraft {
        try await request("GET", "/v1/projects/\(project)/proposals/\(id)/pull-request")
    }

    func publish(project: String, id: String, draft: PullRequestDraft) async throws -> URL {
        struct Result: Decodable { let url: URL }
        let result: Result = try await request("POST", "/v1/projects/\(project)/proposals/\(id)/pull-request",
                                               body: JSONEncoder().encode(draft), timeout: 105)
        return result.url
    }

    func mergeBranch(project: String, id: String) async throws -> GitMergeResult {
        try await request("POST", "/v1/projects/\(project)/proposals/\(id)/merge")
    }

    func restoreBranch(project: String, id: String) async throws {
        let _: EmptyResponse = try await request("POST", "/v1/projects/\(project)/proposals/\(id)/restore")
    }

    private struct EmptyResponse: Decodable {}

    private struct StartGoalRequest: Encodable {
        let projectId: String
        let prompt: String
        let agentId: String
        let skillId: String?
        let execution: ExecutionSettings?
        let clarifications: [Clarification]?
        let kind: TaskKind
        let sourceTaskId: String?
        let draftId: String?
    }

    private struct BrainstormRequest: Encodable {
        let prompt: String
        let agentId: String
        let execution: ExecutionSettings?
        let kind: TaskKind
    }

    private struct AcceptRequest: Encodable {
        let revision: String
        let confirmFailedTests: Bool
    }

    private func request<Response: Decodable>(
        _ method: String, _ path: String, filePath: String? = nil, body: Data? = nil,
        queryItems: [URLQueryItem] = [], timeout: TimeInterval = 30
    ) async throws -> Response {
        var address = URLComponents()
        address.scheme = "http"
        address.host = "127.0.0.1"
        address.port = port
        address.path = path
        let items = queryItems + (filePath.map { [URLQueryItem(name: "path", value: $0)] } ?? [])
        if !items.isEmpty {
            address.queryItems = items
            // Go decodes a literal plus in query strings as a space.
            address.percentEncodedQuery = address.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        }
        guard let url = address.url else { throw LocalError.unavailable }

        var request = URLRequest(url: url, timeoutInterval: timeout)
        request.httpMethod = method
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        if let body {
            request.httpBody = body
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: request)
        } catch {
            throw LocalError.unavailable
        }
        guard let response = response as? HTTPURLResponse else { throw LocalError.unavailable }
        let decoder = JSONDecoder()
        guard (200..<300).contains(response.statusCode) else {
            let failure = try? decoder.decode(ErrorResponse.self, from: data)
            if let failure, failure.code == "repository_missing" {
                throw LocalError.repositoryMissing(failure.message)
            }
            throw LocalError.requestFailed(failure?.message ?? "Local service error (\(response.statusCode)).")
        }
        return try decoder.decode(Response.self, from: data)
    }

    private struct ErrorResponse: Decodable {
        let message: String
        let code: String?
    }
}
