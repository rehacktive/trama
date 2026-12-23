package api

import (
	"context"
	"net/http"

	"trama/core/internal/goal"
	"trama/core/internal/repository"
)

func (s server) startGoal(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ProjectID      string                  `json:"projectId"`
		Kind           goal.TaskKind           `json:"kind"`
		SourceTaskID   string                  `json:"sourceTaskId"`
		DraftID        string                  `json:"draftId"`
		Prompt         string                  `json:"prompt"`
		AgentID        string                  `json:"agentId"`
		SkillID        string                  `json:"skillId"`
		Clarifications []goal.Clarification    `json:"clarifications"`
		Execution      *goal.ExecutionSettings `json:"execution"`
	}
	const maxRequestBytes = 192 * 1024
	if !decode(w, r, maxRequestBytes, &request) {
		return
	}
	project, err := s.repositories.Project(request.ProjectID)
	if err != nil {
		respond(w, nil, err)
		return
	}
	var started goal.Info
	if request.DraftID != "" {
		started, err = s.goals.StartPlanned(r.Context(), project, request.DraftID, request.Prompt, request.AgentID, request.SkillID, request.Clarifications, request.Execution)
	} else {
		started, err = s.goals.Start(r.Context(), project, request.Prompt, request.AgentID, request.SkillID, request.Clarifications, request.Execution, request.Kind, request.SourceTaskID)
	}
	if err != nil {
		respond(w, nil, err)
		return
	}
	writeJSON(w, http.StatusCreated, started)
}

func (s server) brainstormGoal(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Prompt    string                  `json:"prompt"`
		Kind      goal.TaskKind           `json:"kind"`
		AgentID   string                  `json:"agentId"`
		Execution *goal.ExecutionSettings `json:"execution"`
	}
	if !decode(w, r, 6*goal.MaxPromptBytes+16*1024, &request) {
		return
	}
	project, err := s.repositories.Project(r.PathValue("id"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	config, err := s.goals.TaskExecution(project.ID(), request.AgentID, "", request.Execution)
	if err != nil {
		respond(w, nil, err)
		return
	}
	questions, err := s.goals.Brainstorm(r.Context(), request.Prompt, request.AgentID, config, request.Kind)
	respond(w, questions, err)
}

func (s server) executionProfile(w http.ResponseWriter, r *http.Request) {
	project, err := s.repositories.Project(r.PathValue("id"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	if r.Method == http.MethodGet {
		profile, err := s.goals.ExecutionProfile(project.ID())
		respond(w, profile, err)
		return
	}
	var profile goal.ExecutionProfile
	if !decode(w, r, 16*1024, &profile) {
		return
	}
	saved, err := s.goals.SaveExecutionProfile(project.ID(), profile)
	respond(w, saved, err)
}

func (s server) agents(w http.ResponseWriter, r *http.Request) {
	var project *repository.Project
	if id := r.URL.Query().Get("projectId"); id != "" {
		var err error
		project, err = s.repositories.Project(id)
		if err != nil {
			respond(w, nil, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, s.goals.Agents(r.Context(), project))
}

func (s server) cancelGoal(w http.ResponseWriter, r *http.Request) {
	stopping, err := s.goals.Cancel(r.PathValue("id"))
	respond(w, stopping, err)
}

func (s server) restartGoal(w http.ResponseWriter, r *http.Request) {
	started, err := s.goals.Restart(r.Context(), r.PathValue("id"))
	respond(w, started, err)
}

func (s server) reviewGoal(w http.ResponseWriter, r *http.Request) {
	proposal, err := s.goals.Review(r.Context(), r.PathValue("id"))
	respond(w, proposal, err)
}

func (s server) compareGoal(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	proposal, err := s.goals.CompareReviews(r.Context(), r.PathValue("id"), query.Get("from"), query.Get("revision"))
	respond(w, proposal, err)
}

func (s server) acceptGoal(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Revision           string `json:"revision"`
		ConfirmFailedTests bool   `json:"confirmFailedTests"`
	}
	if !decode(w, r, 1024, &request) {
		return
	}
	closed, err := s.goals.Accept(r.Context(), r.PathValue("id"), request.Revision, request.ConfirmFailedTests)
	respond(w, closed, err)
}

func (s server) task(w http.ResponseWriter, r *http.Request) {
	project, err := s.repositories.Project(r.PathValue("id"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	info, err := s.goals.Task(project.ID(), r.PathValue("task"))
	if err == nil && (info.ProposalBranch != "" || info.State == "interrupted") {
		if proposal, err := project.ProposalStatus(r.Context(), info.ID); err == nil {
			info.ApplyProposal(proposal)
		}
	}
	respond(w, info, err)
}

func (s server) branchDiff(w http.ResponseWriter, r *http.Request) {
	project, err := s.repositories.Project(r.PathValue("id"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	proposal, err := project.ProposalDiff(r.Context(), r.PathValue("proposal"))
	respond(w, proposal, err)
}

func (s server) commitDiff(w http.ResponseWriter, r *http.Request) {
	project, err := s.repositories.Project(r.PathValue("id"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	diff, err := project.CommitDiff(r.Context(), r.PathValue("commit"))
	respond(w, diff, err)
}

func (s server) mergeBranch(w http.ResponseWriter, r *http.Request) {
	project, err := s.repositories.Project(r.PathValue("id"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	result, err := project.MergeProposal(context.WithoutCancel(r.Context()), r.PathValue("proposal"))
	if err == nil {
		s.goals.MarkMerged(project, result)
	}
	respond(w, result, err)
}

func (s server) restoreBranch(w http.ResponseWriter, r *http.Request) {
	project, err := s.repositories.Project(r.PathValue("id"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	err = project.RestoreProposalBranch(context.WithoutCancel(r.Context()), r.PathValue("proposal"))
	respond(w, struct{}{}, err)
}

func (s server) verifyGoal(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Command string `json:"command"`
	}
	if !decode(w, r, 6*goal.MaxPromptBytes+1024, &request) {
		return
	}
	verified, err := s.goals.Verify(r.Context(), r.PathValue("id"), request.Command)
	respond(w, verified, err)
}

func (s server) verificationProfile(w http.ResponseWriter, r *http.Request) {
	project, err := s.repositories.Project(r.PathValue("id"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	if r.Method == http.MethodGet {
		profile, err := s.goals.Profile(project.ID())
		respond(w, profile, err)
		return
	}
	var profile goal.VerificationProfile
	if !decode(w, r, 1<<20, &profile) {
		return
	}
	saved, err := s.goals.SaveProfile(project.ID(), profile)
	respond(w, saved, err)
}

func (s server) verifyProfile(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Revision string `json:"revision"`
		CheckID  string `json:"checkId"`
	}
	if !decode(w, r, 4096, &request) {
		return
	}
	info, err := s.goals.RunChecks(r.Context(), r.PathValue("id"), request.Revision, request.CheckID)
	respond(w, info, err)
}

func (s server) discardGoal(w http.ResponseWriter, r *http.Request) {
	closed, err := s.goals.Discard(r.Context(), r.PathValue("id"))
	respond(w, closed, err)
}

func (s server) reviseGoal(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Revision string   `json:"revision"`
		Feedback string   `json:"feedback"`
		DraftIDs []string `json:"draftIds"`
	}
	if !decode(w, r, 6*goal.MaxPromptBytes+1024, &req) {
		return
	}
	info, err := s.goals.Revise(r.Context(), r.PathValue("id"), req.Revision, req.Feedback, req.DraftIDs)
	respond(w, info, err)
}

func (s server) saveComment(w http.ResponseWriter, r *http.Request) {
	var comment goal.ReviewComment
	if !decode(w, r, 64*1024, &comment) {
		return
	}
	if comment.ID != r.PathValue("comment") {
		respond(w, nil, goal.ErrInvalidComment)
		return
	}
	info, err := s.goals.SaveComment(r.PathValue("id"), comment)
	respond(w, info, err)
}

func (s server) removeComment(w http.ResponseWriter, r *http.Request) {
	info, err := s.goals.RemoveComment(r.PathValue("id"), r.PathValue("comment"))
	respond(w, info, err)
}

func (s server) previewGoal(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Revision string `json:"revision"`
		Command  string `json:"command"`
		URL      string `json:"url"`
	}
	if !decode(w, r, 6*goal.MaxPromptBytes+8192, &req) {
		return
	}
	info, err := s.goals.Preview(r.Context(), r.PathValue("id"), req.Revision, req.Command, req.URL)
	respond(w, info, err)
}

func (s server) stopPreview(w http.ResponseWriter, r *http.Request) {
	info, err := s.goals.StopPreview(r.PathValue("id"))
	respond(w, info, err)
}

func (s server) modelRouting(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, s.goals.ModelRoutingStatus())
		return
	}
	var request struct {
		APIKey  *string              `json:"apiKey"`
		Profile *goal.RoutingProfile `json:"profile"`
	}
	if !decode(w, r, 8*1024, &request) {
		return
	}
	if request.APIKey == nil && request.Profile == nil {
		problem(w, http.StatusBadRequest, "Provide a TypeSafe API key or a routing profile.")
		return
	}
	status, err := s.goals.UpdateModelRouting(request.APIKey, request.Profile)
	respond(w, status, err)
}
