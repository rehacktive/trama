package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os/exec"

	"trama/core/internal/analysis"
	"trama/core/internal/goal"
	"trama/core/internal/projectdata"
	"trama/core/internal/repository"
)

type server struct {
	repositories *repository.Service
	goals        *goal.Service
	dataRoot     string
}

type Handler struct {
	http.Handler
	goals *goal.Service
}

func New(token, dataRoot string) *Handler {
	return newHandler(token, goal.DemoRunner{}, dataRoot)
}

func newHandler(token string, runner goal.Runner, dataRoot string) *Handler {
	s := server{repositories: repository.NewService(), goals: goal.New(runner, dataRoot), dataRoot: dataRoot}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/projects/open", s.openProject)
	mux.HandleFunc("POST /v1/projects/create", s.openProject)
	mux.HandleFunc("POST /v1/projects/initialize", s.openProject)
	mux.HandleFunc("GET /v1/projects/{id}", s.project)
	mux.HandleFunc("POST /v1/projects/{id}/analysis", s.project)
	mux.HandleFunc("GET /v1/projects/{id}/verification-profile", s.verificationProfile)
	mux.HandleFunc("PUT /v1/projects/{id}/verification-profile", s.verificationProfile)
	mux.HandleFunc("GET /v1/projects/{id}/execution-profile", s.executionProfile)
	mux.HandleFunc("PUT /v1/projects/{id}/execution-profile", s.executionProfile)
	mux.HandleFunc("GET /v1/projects/{id}/changes", s.localChanges)
	mux.HandleFunc("POST /v1/projects/{id}/changes", s.updateLocalChanges)
	mux.HandleFunc("GET /v1/projects/{id}/changes/diff", s.localDiff)
	mux.HandleFunc("GET /v1/projects/{id}/files", s.readFile)
	mux.HandleFunc("PUT /v1/projects/{id}/files", s.saveFile)
	mux.HandleFunc("POST /v1/projects/{id}/skills", s.changeSkill)
	mux.HandleFunc("DELETE /v1/projects/{id}/skills", s.changeSkill)
	mux.HandleFunc("GET /v1/projects/{id}/tasks/{task}", s.task)
	mux.HandleFunc("POST /v1/projects/{id}/tasks/{task}/follow-ups", s.createFollowUps)
	mux.HandleFunc("PUT /v1/projects/{id}/tasks/{task}/draft", s.savePlanned)
	mux.HandleFunc("DELETE /v1/projects/{id}/tasks/{task}/draft", s.discardPlanned)
	mux.HandleFunc("POST /v1/projects/{id}/tasks/{task}/draft/restore", s.restorePlanned)
	mux.HandleFunc("POST /v1/projects/{id}/brainstorm", s.brainstormGoal)
	mux.HandleFunc("GET /v1/projects/{id}/supervisor", s.supervisor)
	mux.HandleFunc("POST /v1/projects/{id}/supervisor", s.supervisor)
	mux.HandleFunc("GET /v1/projects/{id}/commits/{commit}/diff", s.commitDiff)
	mux.HandleFunc("GET /v1/projects/{id}/proposals/{proposal}/diff", s.branchDiff)
	mux.HandleFunc("POST /v1/projects/{id}/proposals/{proposal}/merge", s.mergeBranch)
	mux.HandleFunc("GET /v1/projects/{id}/proposals/{proposal}/pull-request", s.pullRequest)
	mux.HandleFunc("POST /v1/projects/{id}/proposals/{proposal}/pull-request", s.pullRequest)
	mux.HandleFunc("POST /v1/projects/{id}/proposals/{proposal}/restore", s.restoreBranch)
	mux.HandleFunc("POST /v1/goals", s.startGoal)
	mux.HandleFunc("GET /v1/agents", s.agents)
	mux.HandleFunc("GET /v1/model-routing", s.modelRouting)
	mux.HandleFunc("PUT /v1/model-routing", s.modelRouting)
	mux.HandleFunc("POST /v1/goals/{id}/cancel", s.cancelGoal)
	mux.HandleFunc("POST /v1/goals/{id}/restart", s.restartGoal)
	mux.HandleFunc("GET /v1/goals/{id}/diff", s.reviewGoal)
	mux.HandleFunc("GET /v1/goals/{id}/comparison", s.compareGoal)
	mux.HandleFunc("POST /v1/goals/{id}/accept", s.acceptGoal)
	mux.HandleFunc("POST /v1/goals/{id}/discard", s.discardGoal)
	mux.HandleFunc("POST /v1/goals/{id}/revise", s.reviseGoal)
	mux.HandleFunc("PUT /v1/goals/{id}/comments/{comment}", s.saveComment)
	mux.HandleFunc("DELETE /v1/goals/{id}/comments/{comment}", s.removeComment)
	mux.HandleFunc("POST /v1/goals/{id}/preview", s.previewGoal)
	mux.HandleFunc("DELETE /v1/goals/{id}/preview", s.stopPreview)
	mux.HandleFunc("POST /v1/goals/{id}/verify", s.verifyGoal)
	mux.HandleFunc("POST /v1/goals/{id}/verify-profile", s.verifyProfile)
	authenticated := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			problem(w, http.StatusUnauthorized, "This local session is unauthorized.")
			return
		}
		mux.ServeHTTP(w, r)
	})
	return &Handler{Handler: authenticated, goals: s.goals}
}

func (h *Handler) Close() { h.goals.Close() }

func (s server) openProject(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Path string `json:"path"`
	}
	if !decode(w, r, 64*1024, &request) {
		return
	}
	open := s.repositories.Open
	switch r.URL.Path {
	case "/v1/projects/create":
		open = s.repositories.Create
	case "/v1/projects/initialize":
		open = s.repositories.Initialize
	}
	project, err := open(r.Context(), request.Path)
	if err != nil {
		respond(w, nil, err)
		return
	}
	opened, err := s.repositories.Project(project.ID)
	if err != nil {
		respond(w, nil, err)
		return
	}
	if err := s.goals.RestoreProject(context.WithoutCancel(r.Context()), opened); err != nil {
		log.Printf("restore tasks: %v", err)
	}
	s.writeProject(w, opened, project, false)
}

func (s server) project(w http.ResponseWriter, r *http.Request) {
	project, err := s.repositories.Project(r.PathValue("id"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	snapshot, err := project.Snapshot(r.Context())
	if err != nil {
		respond(w, nil, err)
		return
	}
	if err := s.goals.RestoreProject(context.WithoutCancel(r.Context()), project); err != nil {
		log.Printf("restore tasks: %v", err)
	}
	s.writeProject(w, project, snapshot, r.Method == http.MethodPost)
}

type projectResponse struct {
	repository.Snapshot
	Analysis            *analysis.Report          `json:"analysis,omitempty"`
	LocalCommands       analysis.LocalCommands    `json:"localCommands"`
	Tasks               []goal.Info               `json:"tasks"`
	Warnings            []string                  `json:"warnings,omitempty"`
	VerificationProfile *goal.VerificationProfile `json:"verificationProfile,omitempty"`
	ExecutionProfile    *goal.ExecutionProfile    `json:"executionProfile,omitempty"`
	SuggestedChecks     []goal.ProfileCheck       `json:"suggestedChecks"`
}

func (s server) writeProject(w http.ResponseWriter, project *repository.Project, snapshot repository.Snapshot, regenerate bool) {
	response := projectResponse{Snapshot: snapshot, LocalCommands: analysis.ProjectCommands(project, snapshot)}
	response.SuggestedChecks = goal.SuggestedChecks(response.LocalCommands)
	var profileErr error
	response.VerificationProfile, profileErr = s.goals.Profile(project.ID())
	if profileErr != nil {
		log.Printf("read verification profile: %v", profileErr)
		response.Warnings = append(response.Warnings, "The verification profile could not be loaded.")
	}
	executionProfile, executionErr := s.goals.ExecutionProfile(project.ID())
	if executionErr != nil {
		log.Printf("read execution profile: %v", executionErr)
		response.Warnings = append(response.Warnings, "The execution profile could not be loaded.")
	} else {
		response.ExecutionProfile = &executionProfile
	}
	if snapshot.Commits != nil && len(snapshot.Commits) == 0 {
		response.Warnings = append(response.Warnings, "Create the first commit in Local Changes before starting a task.")
	}
	loadAnalysis := analysis.Load
	if regenerate {
		loadAnalysis = analysis.Regenerate
	}
	report, err := loadAnalysis(projectdata.Directory(s.dataRoot, project.ID()), project, snapshot)
	if err == nil {
		response.Analysis = &report
	} else {
		log.Printf("project analysis: %v", err)
		if regenerate {
			problem(w, http.StatusInternalServerError, "Trama could not save the regenerated analysis.")
			return
		}
		response.Warnings = append(response.Warnings, "The Markdown analysis is unavailable in Trama's data folder.")
	}
	response.Tasks, err = s.goals.History(project.ID())
	if err != nil {
		log.Printf("read task archive: %v", err)
		response.Warnings = append(response.Warnings, "Some tasks could not be loaded from the local archive.")
	}
	branches := make(map[string]repository.ProposalBranch, len(snapshot.Proposals))
	for _, proposal := range snapshot.Proposals {
		branches[proposal.ID] = proposal
	}
	for i, task := range response.Tasks {
		if proposal, exists := branches[task.ID]; exists && (task.Commit != "" || task.State == "interrupted") {
			response.Tasks[i].ApplyProposal(proposal)
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (s server) readFile(w http.ResponseWriter, r *http.Request) {
	project, err := s.repositories.Project(r.PathValue("id"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	document, err := project.ReadFile(r.URL.Query().Get("path"))
	respond(w, document, err)
}

func (s server) changeSkill(w http.ResponseWriter, r *http.Request) {
	project, err := s.repositories.Project(r.PathValue("id"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	name := r.URL.Query().Get("path")
	if r.Method == http.MethodPost {
		doc, err := project.CreateSkill(name)
		if errors.Is(err, fs.ErrExist) {
			problem(w, http.StatusConflict, "A skill with this name already exists.")
			return
		}
		respond(w, doc, err)
		return
	}
	var request struct {
		Version string `json:"version"`
	}
	if !decode(w, r, 1024, &request) {
		return
	}
	respond(w, struct{}{}, project.DeleteSkill(name, request.Version))
}

func (s server) saveFile(w http.ResponseWriter, r *http.Request) {
	project, err := s.repositories.Project(r.PathValue("id"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	var request struct {
		Content *string `json:"content"`
		Version string  `json:"version"`
	}
	if !decode(w, r, 6*repository.MaxFileBytes+1024, &request) {
		return
	}
	if request.Content == nil || request.Version == "" {
		problem(w, http.StatusBadRequest, "File contents and version are required.")
		return
	}
	document, err := project.SaveFile(r.URL.Query().Get("path"), request.Version, *request.Content)
	respond(w, document, err)
}

func decode[T any](w http.ResponseWriter, r *http.Request, maxBytes int64, value *T) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(value)
	if err == nil {
		err = decoder.Decode(new(any))
		if errors.Is(err, io.EOF) {
			return true
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		problem(w, http.StatusRequestEntityTooLarge, "The request exceeds the size limit.")
	} else {
		problem(w, http.StatusBadRequest, "The JSON request is invalid.")
	}
	return false
}

func respond(w http.ResponseWriter, value any, err error) {
	if err == nil {
		writeJSON(w, http.StatusOK, value)
		return
	}
	switch {
	case errors.Is(err, repository.ErrOrigin), errors.Is(err, repository.ErrGitHubAuth), errors.Is(err, repository.ErrPush), errors.Is(err, repository.ErrCreatePR):
		problem(w, http.StatusConflict, err.Error())
	case errors.Is(err, repository.ErrInvalidPath):
		problem(w, http.StatusBadRequest, "The path is invalid.")
	case errors.Is(err, repository.ErrProjectNotEmpty):
		problem(w, http.StatusConflict, "Choose an empty folder for the new project.")
	case errors.Is(err, repository.ErrRepositoryMissing):
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{
			Message: "The selected folder is not a Git repository.",
			Code:    "repository_missing",
		})
	case errors.Is(err, repository.ErrNotRepository):
		problem(w, http.StatusUnprocessableEntity, "Select a folder inside an accessible Git worktree.")
	case errors.Is(err, exec.ErrNotFound):
		problem(w, http.StatusServiceUnavailable, "Git is unavailable. Install Git to open or create a project.")
	case errors.Is(err, repository.ErrUnknownProject):
		problem(w, http.StatusNotFound, "Reopen the project to continue.")
	case errors.Is(err, fs.ErrNotExist):
		problem(w, http.StatusNotFound, "The file or folder no longer exists.")
	case errors.Is(err, fs.ErrPermission):
		problem(w, http.StatusForbidden, "Trama cannot access the file or folder.")
	case errors.Is(err, repository.ErrUnsupportedFile):
		problem(w, http.StatusUnprocessableEntity, "The editor supports regular UTF-8 text files.")
	case errors.Is(err, repository.ErrFileTooLarge):
		problem(w, http.StatusRequestEntityTooLarge, "The editor supports files up to 2 MiB.")
	case errors.Is(err, repository.ErrFileChanged):
		problem(w, http.StatusConflict, "The file changed on disk. Copy your edits before reloading it.")
	case errors.Is(err, goal.ErrSupervisorBusy):
		problem(w, http.StatusConflict, err.Error())
	case errors.Is(err, goal.ErrInvalidSupervisorRequest):
		problem(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, goal.ErrInvalidPrompt):
		problem(w, http.StatusBadRequest, "Enter an objective of up to 4,096 bytes.")
	case errors.Is(err, goal.ErrInvalidTaskKind):
		problem(w, http.StatusBadRequest, "Choose a supported task type.")
	case errors.Is(err, goal.ErrInvalidSource):
		problem(w, http.StatusConflict, "Choose an approved source task in this project.")
	case errors.Is(err, goal.ErrInvalidPlanItem):
		problem(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, goal.ErrTaskBlocked), errors.Is(err, goal.ErrNotPlanned):
		problem(w, http.StatusConflict, err.Error())
	case errors.Is(err, goal.ErrDevelopmentOnly):
		problem(w, http.StatusConflict, err.Error())
	case errors.Is(err, goal.ErrInvalidResult):
		problem(w, http.StatusConflict, "Refresh and review a valid result before approving it.")
	case errors.Is(err, goal.ErrInvalidClarifications):
		problem(w, http.StatusBadRequest, "Submit up to five brainstorm answers of up to 4,096 bytes each.")
	case errors.Is(err, goal.ErrBrainstormFailed):
		problem(w, http.StatusBadGateway, err.Error())
	case errors.Is(err, goal.ErrBrainstormTimeout):
		problem(w, http.StatusGatewayTimeout, "The agent took too long to analyze the objective. Try again.")
	case errors.Is(err, goal.ErrInvalidCommand):
		problem(w, http.StatusBadRequest, "Enter a test command of up to 4,096 bytes.")
	case errors.Is(err, goal.ErrInvalidProfile):
		problem(w, http.StatusBadRequest, "Use up to 32 uniquely identified checks, each with a name and a command of up to 4,096 bytes.")
	case errors.Is(err, goal.ErrInvalidExecution):
		problem(w, http.StatusBadRequest, "Choose valid model identifiers and reasoning levels for the selected agent.")
	case errors.Is(err, goal.ErrInvalidRoutingProfile):
		problem(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, goal.ErrNoChecks):
		problem(w, http.StatusConflict, "Configure the verification checks before running them.")
	case errors.Is(err, goal.ErrChecksRunning):
		problem(w, http.StatusConflict, "Wait for the verification checks to finish.")
	case errors.Is(err, goal.ErrInvalidComment):
		problem(w, http.StatusConflict, "The review comment is invalid or refers to an older revision.")
	case errors.Is(err, goal.ErrPreviewUnavailable):
		problem(w, http.StatusUnprocessableEntity, "Trama found no local preview recipe in this revision.")
	case errors.Is(err, goal.ErrInvalidPreview):
		problem(w, http.StatusBadRequest, "Enter a start command and a loopback HTTP URL with an explicit port, such as http://127.0.0.1:8080/.")
	case errors.Is(err, goal.ErrConfirmTests):
		problem(w, http.StatusConflict, "Confirm that you want to accept the proposal with failing tests.")
	case errors.Is(err, goal.ErrUnknownGoal):
		problem(w, http.StatusNotFound, "The task is unavailable in this session.")
	case errors.Is(err, goal.ErrClosedGoal):
		problem(w, http.StatusConflict, "The proposal is already closed.")
	case errors.Is(err, goal.ErrGoalRunning):
		problem(w, http.StatusConflict, "Review will be available when the agent finishes.")
	case errors.Is(err, goal.ErrUnknownAgent):
		problem(w, http.StatusBadRequest, "The selected agent is unavailable.")
	case errors.Is(err, goal.ErrUnknownSkill):
		problem(w, http.StatusBadRequest, "Choose a skill supported by the selected agent.")
	case errors.Is(err, goal.ErrUnavailableSkill):
		problem(w, http.StatusConflict, "The selected skill is unavailable in this branch's committed files.")
	case errors.Is(err, goal.ErrCodexUnavailable):
		problem(w, http.StatusServiceUnavailable, "Codex CLI not found. Install Codex or set TRAMA_CODEX_PATH to its executable.")
	case errors.Is(err, goal.ErrClaudeUnavailable):
		problem(w, http.StatusServiceUnavailable, "Claude Code CLI not found. Install Claude Code or set TRAMA_CLAUDE_PATH to its executable.")
	case errors.Is(err, goal.ErrServiceClosed):
		problem(w, http.StatusServiceUnavailable, "The local service is shutting down.")
	case errors.Is(err, goal.ErrReviewNeeded):
		problem(w, http.StatusConflict, "Refresh the diff and check that the proposal contains changes.")
	case errors.Is(err, repository.ErrDirtyProject):
		problem(w, http.StatusConflict, "The worktree has local changes. Open Local Changes to commit or stash them.")
	case errors.Is(err, repository.ErrInvalidLocalAction):
		problem(w, http.StatusBadRequest, "Choose a valid local change action.")
	case errors.Is(err, repository.ErrInvalidCommitMessage):
		problem(w, http.StatusBadRequest, "Enter a commit message of up to 4,096 bytes.")
	case errors.Is(err, repository.ErrMissingLocalChange):
		problem(w, http.StatusConflict, "The changes have moved or are already gone. Refresh Local Changes and try again.")
	case errors.Is(err, repository.ErrUnknownStash):
		problem(w, http.StatusNotFound, "The selected stash is no longer available.")
	case errors.Is(err, repository.ErrIgnoredStashPath):
		problem(w, http.StatusConflict, err.Error())
	case errors.Is(err, repository.ErrIncompleteStash):
		problem(w, http.StatusConflict, "Git left some local changes in the worktree. Review the remaining files and check Stashes.")
	case errors.Is(err, repository.ErrLocalGitCommand):
		problem(w, http.StatusConflict, err.Error())
	case errors.Is(err, repository.ErrGitOperation):
		problem(w, http.StatusConflict, "Finish the Git operation in progress before trying again.")
	case errors.Is(err, repository.ErrBranchRequired):
		problem(w, http.StatusUnprocessableEntity, "Check out a Git branch with at least one commit before starting a task.")
	case errors.Is(err, repository.ErrBaseChanged):
		problem(w, http.StatusConflict, "The base commit or target branch changed. The proposed changes are still available.")
	case errors.Is(err, repository.ErrUnknownProposal):
		problem(w, http.StatusNotFound, "The proposal branch is unavailable in this repository.")
	case errors.Is(err, repository.ErrUnknownCommit):
		problem(w, http.StatusNotFound, "The commit is unavailable in this repository.")
	case errors.Is(err, repository.ErrProposalRef):
		problem(w, http.StatusConflict, "The branch name is already in use, or the branch was deleted or changed after review.")
	case errors.Is(err, repository.ErrTargetBranch):
		problem(w, http.StatusConflict, "Check out the proposal's target branch before merging.")
	case errors.Is(err, repository.ErrMergeConflict):
		problem(w, http.StatusConflict, "The merge has conflicts. The proposal is still available for review.")
	case errors.Is(err, repository.ErrProposalChanged):
		problem(w, http.StatusConflict, "The proposal changed. Reload the diff before accepting it.")
	case errors.Is(err, repository.ErrReviewSnapshot):
		problem(w, http.StatusNotFound, "The selected review snapshot is unavailable.")
	case errors.Is(err, repository.ErrWorktreeChanged):
		problem(w, http.StatusConflict, "The temporary Git worktree changed, which prevents this proposal from being applied.")
	case errors.Is(err, repository.ErrProposalTooLarge):
		problem(w, http.StatusRequestEntityTooLarge, "The proposal exceeds the 2 MiB review limit.")
	case errors.Is(err, repository.ErrUnreadableDiff):
		problem(w, http.StatusUnprocessableEntity, "The proposal contains a path or diff that Trama cannot display.")
	case errors.Is(err, repository.ErrGitIdentity):
		problem(w, http.StatusConflict, "Set your Git name and email to create the proposal commit.")
	case errors.Is(err, repository.ErrIntegration):
		problem(w, http.StatusConflict, "Git declined the merge. The proposal branch is still available.")
	default:
		log.Printf("local request: %v", err)
		problem(w, http.StatusInternalServerError, "The project operation failed.")
	}
}

type errorResponse struct {
	Message string `json:"message"`
	Code    string `json:"code,omitempty"`
}

func problem(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorResponse{Message: message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("local response: %v", err)
	}
}
