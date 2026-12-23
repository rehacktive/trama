package goal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"trama/core/internal/analysis"
	"trama/core/internal/projectdata"
	"trama/core/internal/repository"
)

var (
	ErrInvalidPrompt    = errors.New("invalid goal description")
	ErrUnknownGoal      = errors.New("unknown goal")
	ErrClosedGoal       = errors.New("the goal is closed")
	ErrReviewNeeded     = errors.New("a current, non-empty review is required")
	ErrServiceClosed    = errors.New("the goal service is shutting down")
	ErrUnknownAgent     = errors.New("unknown agent")
	ErrUnknownSkill     = errors.New("unknown skill for this agent")
	ErrUnavailableSkill = errors.New("the skill is not in this checkout's base commit")
	ErrGoalRunning      = errors.New("the agent is still running")
)

const MaxPromptBytes = 4096

type Runner interface {
	Run(ctx context.Context, directory, prompt string, emit func(ActivityUpdate)) (string, error)
}

type ReviewRound struct {
	Summary  string `json:"summary"`
	Feedback string `json:"feedback"`
}

type ReviewResult struct {
	repository.Proposal
	ReviewRevisions []ReviewRevision       `json:"reviewRevisions,omitempty"`
	Result          *TaskResult            `json:"result,omitempty"`
	ResultError     string                 `json:"resultError,omitempty"`
	PreviewCommand  string                 `json:"previewCommand,omitempty"`
	LocalCommands   analysis.LocalCommands `json:"localCommands"`
	CheckResults    []CheckResult          `json:"checkResults,omitempty"`
	UpdatedAt       int64                  `json:"updatedAt"`
}

type Info struct {
	Feedback           []ReviewRound           `json:"feedback,omitempty"`
	PreviewCommand     string                  `json:"previewCommand,omitempty"`
	LocalCommands      *analysis.LocalCommands `json:"localCommands,omitempty"`
	Build              *Verification           `json:"build,omitempty"`
	PreviewURL         string                  `json:"previewURL,omitempty"`
	ID                 string                  `json:"id"`
	ProjectID          string                  `json:"projectId"`
	Kind               TaskKind                `json:"kind"`
	Title              string                  `json:"title,omitempty"`
	SourceTaskID       string                  `json:"sourceTaskId,omitempty"`
	SourceItem         *int                    `json:"sourceItem,omitempty"`
	DependsOn          []string                `json:"dependsOn,omitempty"`
	DocumentPath       string                  `json:"documentPath,omitempty"`
	DocumentModified   bool                    `json:"documentModified,omitempty"`
	Result             *TaskResult             `json:"result,omitempty"`
	ResultError        string                  `json:"resultError,omitempty"`
	AgentID            string                  `json:"agentId,omitempty"`
	SkillID            string                  `json:"skillId,omitempty"`
	Execution          *ExecutionSettings      `json:"execution,omitempty"`
	Prompt             string                  `json:"prompt"`
	Clarifications     []Clarification         `json:"clarifications,omitempty"`
	Branch             string                  `json:"branch"`
	WorktreePath       string                  `json:"worktreePath,omitempty"`
	WorktreeGitDir     string                  `json:"worktreeGitDir,omitempty"`
	BaseCommit         string                  `json:"baseCommit"`
	State              string                  `json:"state"`
	Outcome            string                  `json:"outcome"`
	Summary            string                  `json:"summary"`
	Commit             string                  `json:"commit,omitempty"`
	ProposalBranch     string                  `json:"proposalBranch,omitempty"`
	MergeCommit        string                  `json:"mergeCommit,omitempty"`
	Revision           string                  `json:"revision,omitempty"`
	Warning            string                  `json:"warning,omitempty"`
	CreatedAt          int64                   `json:"createdAt"`
	UpdatedAt          int64                   `json:"updatedAt"`
	Files              []File                  `json:"files,omitempty"`
	Verification       *Verification           `json:"verification,omitempty"`
	Activity           []Activity              `json:"activity,omitempty"`
	LiveActivity       string                  `json:"liveActivity,omitempty"`
	StopRequested      bool                    `json:"stopRequested,omitempty"`
	SavedDiff          *repository.Proposal    `json:"savedDiff,omitempty"`
	ReviewRevisions    []ReviewRevision        `json:"reviewRevisions,omitempty"`
	ReviewComments     []ReviewComment         `json:"reviewComments,omitempty"`
	CheckResults       []CheckResult           `json:"checkResults,omitempty"`
	AutomaticRevisions []string                `json:"automaticRevisions,omitempty"`
	AutomaticFixes     int                     `json:"automaticFixes,omitempty"`
}

type Agent struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Available bool    `json:"available"`
	Message   string  `json:"message,omitempty"`
	Skills    []Skill `json:"skills,omitempty"`
}

type Skill struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

const reviewGoSkillID = "review-go-changes"
const reviewGoSkillPath = ".agents/skills/" + reviewGoSkillID + "/SKILL.md"

type ActivityUpdate struct {
	Kind           string `json:"kind"`
	Message        string `json:"message"`
	Detail         string `json:"detail,omitempty"`
	Command        string `json:"command,omitempty"`
	Output         string `json:"output,omitempty"`
	Model          string `json:"model,omitempty"`
	RequestedModel string `json:"requestedModel,omitempty"`
	State          string `json:"state,omitempty"`
	ExitCode       *int   `json:"exitCode,omitempty"`
	itemID         string
	transient      bool
}

type Activity struct {
	ID         int   `json:"id"`
	Time       int64 `json:"time"`
	FinishedAt int64 `json:"finishedAt,omitempty"`
	ActivityUpdate
}

type File struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

const (
	planned     = "planned"
	running     = "running"
	inReview    = "review"
	queued      = "queued"
	accepted    = "accepted"
	discarded   = "discarded"
	interrupted = "interrupted"
)

type execution struct {
	runner         Runner
	project        *repository.Project
	previewDir     string
	closeServer    func()
	previewRecipe  analysis.PreviewRecipe
	previewProcess *previewProcess
	mu             sync.Mutex
	info           Info
	worktree       *repository.Worktree
	key            string
	reviewed       string
	stop           context.CancelFunc
	nextEvent      int
}

type Service struct {
	runner         Runner
	mu             sync.Mutex
	restoreMu      sync.Mutex
	planMu         sync.Mutex
	supervisorMu   sync.Mutex
	supervising    map[string]bool
	goals          map[string]*execution
	starts         sync.WaitGroup
	runs           sync.WaitGroup
	closed         bool
	dataRoot       string
	routingKey     string
	routingProfile RoutingProfile
	runContext     context.Context
	stopRuns       context.CancelFunc
}

func New(runner Runner, dataRoot string) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{
		runner: runner, dataRoot: dataRoot, routingKey: strings.TrimSpace(os.Getenv("TYPESAFE_API_KEY")),
		routingProfile: loadRoutingProfile(dataRoot), goals: make(map[string]*execution),
		runContext: ctx, stopRuns: cancel, supervising: make(map[string]bool),
	}
}

func (s *Service) Agents(ctx context.Context, project *repository.Project) []Agent {
	_, err := resolveCodex()
	codex := Agent{ID: "codex", Name: "Codex", Available: err == nil}
	if err != nil {
		codex.Message = "Codex CLI not found. Install Codex or set TRAMA_CODEX_PATH to its executable."
	} else if project != nil && project.HasCommittedFile(ctx, "HEAD", reviewGoSkillPath) {
		codex.Skills = []Skill{{ID: reviewGoSkillID, Name: "Review Go Changes"}}
	}
	_, err = resolveClaude()
	claude := Agent{ID: "claude", Name: "Claude Code", Available: err == nil}
	if err != nil {
		claude.Message = "Claude Code CLI not found. Install Claude Code or set TRAMA_CLAUDE_PATH to its executable."
	} else if project != nil {
		claude.Skills = claudeSkills(project.CommittedFiles(ctx, claudeSkillDirectory))
	}
	return []Agent{codex, claude, {ID: "demo", Name: "Demo", Available: true}}
}

func validatePrompt(prompt string) (string, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" || len(prompt) > MaxPromptBytes || strings.ContainsRune(prompt, 0) {
		return "", ErrInvalidPrompt
	}
	return prompt, nil
}

func (s *Service) Start(ctx context.Context, project *repository.Project, prompt, agentID, skillID string, clarifications []Clarification, requested *ExecutionSettings, kind TaskKind, sourceTaskID string) (Info, error) {
	return s.start(ctx, project, prompt, agentID, skillID, clarifications, requested, kind, sourceTaskID, nil)
}

func (s *Service) start(ctx context.Context, project *repository.Project, prompt, agentID, skillID string, clarifications []Clarification, requested *ExecutionSettings, kind TaskKind, sourceTaskID string, draft *Info) (Info, error) {
	prompt, err := validatePrompt(prompt)
	if err != nil {
		return Info{}, err
	}
	kind, err = normalizeKind(kind)
	if err != nil {
		return Info{}, err
	}
	if sourceTaskID != "" {
		source, err := s.Task(project.ID(), sourceTaskID)
		if err != nil || source.State != accepted || source.Kind.IsDevelopment() || source.Result == nil {
			return Info{}, ErrInvalidSource
		}
	}
	clarifications, err = validateClarifications(clarifications)
	if err != nil {
		return Info{}, err
	}
	if agentID == "" {
		agentID = "demo"
	}
	config, err := s.TaskExecution(project.ID(), agentID, skillID, requested)
	if err != nil {
		return Info{}, err
	}
	runner, skillPath, err := s.taskRunner(project, agentID, skillID, config, kind)
	if err != nil {
		return Info{}, err
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return Info{}, err
	}
	id := hex.EncodeToString(random[:])
	var dependencies []string
	if draft != nil {
		id = draft.ID
		dependencies, err = s.dependencyCommits(ctx, project, *draft)
		if err != nil {
			return Info{}, err
		}
	}
	key := project.RepositoryKey()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return Info{}, ErrServiceClosed
	}
	s.starts.Add(1)
	s.mu.Unlock()
	defer s.starts.Done()

	// Keep the goal discoverable even if the client loses the response.
	ctx = context.WithoutCancel(ctx)
	started := time.Now().UnixMilli()
	worktree, err := project.CreateWorktree(ctx, filepath.Join(projectdata.Directory(s.dataRoot, project.ID()), "Worktrees"))
	if err == nil {
		for _, commit := range dependencies {
			included, checkErr := project.ContainsCommit(ctx, commit, worktree.BaseCommit())
			if checkErr != nil || !included {
				if removeErr := worktree.Remove(ctx); removeErr != nil {
					worktree.Release()
					log.Printf("remove blocked task worktree: %v", removeErr)
				}
				return Info{}, fmt.Errorf("%w: the checked-out branch does not contain a prerequisite proposal", ErrTaskBlocked)
			}
		}
	}
	if err == nil && skillPath != "" && !project.HasCommittedFile(ctx, worktree.BaseCommit(), skillPath) {
		if removeErr := worktree.Remove(ctx); removeErr != nil {
			worktree.Release()
			log.Printf("remove worktree after unavailable skill: %v", removeErr)
		}
		err = ErrUnavailableSkill
	}
	if err != nil {
		return Info{}, err
	}
	info := Info{
		ID: id, ProjectID: project.ID(), AgentID: agentID, SkillID: skillID, Prompt: prompt, Branch: worktree.Branch(), BaseCommit: worktree.BaseCommit(),
		Kind: kind, SourceTaskID: sourceTaskID,
		Clarifications: clarifications, WorktreePath: worktree.Directory(), WorktreeGitDir: worktree.GitDirectory(),
		State: running, Outcome: running, Summary: "The agent is preparing the proposal.",
		CreatedAt: started, UpdatedAt: time.Now().UnixMilli(),
	}
	if draft != nil {
		info.Title, info.SourceItem, info.DependsOn = draft.Title, draft.SourceItem, draft.DependsOn
		info.CreatedAt = draft.CreatedAt
		info.UpdatedAt = max(draft.UpdatedAt+1, info.UpdatedAt)
	}
	if agentID == "codex" || agentID == "claude" {
		info.Execution = &config
	}
	runCtx, stop := context.WithCancel(s.runContext)
	g := &execution{project: project, runner: runner, info: info, worktree: worktree, key: key, stop: stop}
	s.restoreMu.Lock()
	if err := s.record(&g.info); err != nil {
		s.restoreMu.Unlock()
		stop()
		if cleanupErr := worktree.Remove(ctx); cleanupErr != nil {
			worktree.Release()
			log.Printf("remove unrecorded worktree: %v", cleanupErr)
		}
		return Info{}, err
	}
	s.mu.Lock()
	s.goals[id] = g
	s.mu.Unlock()
	s.restoreMu.Unlock()
	if agentID == "demo" {
		return s.run(runCtx, g, runner, false), nil
	}
	s.runs.Add(1)
	go func() {
		defer s.runs.Done()
		s.run(runCtx, g, runner, false)
	}()
	return info, nil
}

func (s *Service) taskRunner(project *repository.Project, agentID, skillID string, config ExecutionSettings, kind TaskKind) (Runner, string, error) {
	var skillPath string
	if skillID != "" {
		switch {
		case agentID == "codex" && skillID == reviewGoSkillID:
			if !kind.IsDevelopment() {
				return nil, "", ErrDevelopmentOnly
			}
			skillPath = reviewGoSkillPath
		case agentID == "claude" && claudeSkillName.MatchString(skillID):
			skillPath = claudeSkillDirectory + "/" + skillID + "/SKILL.md"
		default:
			return nil, "", ErrUnknownSkill
		}
	}
	var runner Runner = s.runner
	switch agentID {
	case "", "demo":
	case "codex":
		codex, err := resolveCodex()
		if err != nil {
			return nil, "", err
		}
		codex.reviewGoChanges = skillID == reviewGoSkillID
		codex.execution = config
		codex.router = func() modelRouter { return s.routerFor("codex") }
		codex.kind = kind
		runner = codex
	case "claude":
		claude, err := resolveClaude()
		if err != nil {
			return nil, "", err
		}
		claude.gitDirectory = project.RepositoryKey()
		claude.skillPath = skillPath
		claude.execution = config
		claude.router = func() modelRouter { return s.routerFor("claude") }
		claude.kind = kind
		runner = claude
	default:
		return nil, "", ErrUnknownAgent
	}
	return runner, skillPath, nil
}

func (s *Service) run(ctx context.Context, g *execution, runner Runner, restarting bool) Info {
	defer g.stop()
	g.mu.Lock()
	info := g.info
	prompt := info.implementationPrompt()
	ctx = context.WithValue(ctx, routingTaskKey{}, "Task type: "+string(info.Kind)+"\nSkill: "+info.SkillID+"\nObjective:\n"+prompt)
	g.mu.Unlock()
	if info.SourceTaskID != "" {
		if source, err := s.Task(info.ProjectID, info.SourceTaskID); err == nil && source.Result != nil {
			prompt += "\n\nUse the following approved source task report as reference material for the current objective and feedback.\n\nSource objective:\n" + source.Prompt + "\n\nSource report:\n" + source.Result.Markdown
		}
	}
	prompt += info.resultInstructions()
	if restarting {
		prompt += "\n\nContinue from the existing changes in this worktree. Inspect the work already done and complete the objective and any previous review feedback."
	}
	emit := func(update ActivityUpdate) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if update.transient {
			if g.info.LiveActivity != update.Message {
				g.info.LiveActivity = update.Message
				g.info.UpdatedAt = max(g.info.UpdatedAt+1, time.Now().UnixMilli())
			}
			return
		}
		g.info.LiveActivity = ""
		if update.Kind == "subagent" && update.RequestedModel == "" && g.info.Execution != nil {
			config := g.info.Execution
			update.RequestedModel = config.Subagents.Model
			switch update.Message {
			case "Correctness reviewer":
				if config.ReviewGo.Correctness.Model != "" {
					update.RequestedModel = config.ReviewGo.Correctness.Model
				}
			case "Test coverage reviewer":
				if config.ReviewGo.TestCoverage.Model != "" {
					update.RequestedModel = config.ReviewGo.TestCoverage.Model
				}
			}
		}
		g.addEvent(update)
		s.record(&g.info)
	}
	var summary string
	var err error
	if demo, ok := runner.(DemoRunner); ok && !info.Kind.IsDevelopment() {
		summary, err = demo.runResult(ctx, g.worktree.Directory(), info)
	} else {
		summary, err = runner.Run(context.WithValue(ctx, worktreeLeaseKey{}, g.worktree.Lease()), g.worktree.Directory(), prompt, emit)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.info.State = inReview
	g.info.Outcome = "completed"
	g.info.Summary = summary
	g.info.LiveActivity = ""
	g.info.StopRequested = false
	unfinished := "unknown"
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		g.info.Outcome = interrupted
		g.info.Summary = "The run was interrupted. You can review the changes made so far."
		unfinished = interrupted
	case err != nil:
		log.Printf("local agent: %v", err)
		g.info.Outcome = "failed"
		g.info.Summary = "The agent encountered an error. You can review the changes made so far."
		var failure runnerFailure
		if errors.As(err, &failure) {
			g.info.Summary = failure.Error()
		}
		g.addEvent(ActivityUpdate{Kind: "error", Message: g.info.Summary})
	}
	g.finishActivity(unfinished)
	// Save partial changes even when shutdown canceled the agent.
	if err := g.captureReview(context.WithoutCancel(ctx)); err != nil {
		log.Printf("capture task changes: %v", err)
	}
	g.addEvent(ActivityUpdate{Kind: "status", Message: "The worktree is ready for review."})
	s.automaticChecks(g)
	s.record(&g.info)
	return g.info
}

func (g *execution) addEvent(update ActivityUpdate) {
	const maxEvents = 80
	now := time.Now().UnixMilli()
	if update.itemID != "" {
		for i, old := range g.info.Activity {
			if old.itemID != update.itemID {
				continue
			}
			if update.State == running && update.Model == old.Model && update.RequestedModel == old.RequestedModel {
				return
			}
			if update.Message == "" {
				update.Kind, update.Message = old.Kind, old.Message
			}
			// Readers may be encoding an earlier snapshot of the activity slice.
			g.info.Activity = slices.Clone(g.info.Activity)
			finishedAt := old.FinishedAt
			if old.State == running && update.State != running {
				finishedAt = now
			}
			g.info.Activity[i] = Activity{ID: old.ID, Time: old.Time, FinishedAt: finishedAt, ActivityUpdate: update}
			g.info.UpdatedAt = max(g.info.UpdatedAt+1, now)
			return
		}
	}
	if len(g.info.Activity) >= maxEvents {
		routine := func(activity ActivityUpdate) bool {
			return (activity.Kind == "command" || activity.Kind == "inspect") &&
				activity.State != "failed" && activity.State != running
		}
		index := slices.IndexFunc(g.info.Activity, func(event Activity) bool { return routine(event.ActivityUpdate) })
		if index < 0 {
			if routine(update) {
				return
			}
			index = 0
		}
		g.info.Activity = slices.Delete(slices.Clone(g.info.Activity), index, index+1)
	}
	if update.Message == "" {
		update.Message = "Shell command"
	}
	g.nextEvent++
	g.info.UpdatedAt = max(g.info.UpdatedAt+1, now)
	g.info.Activity = append(g.info.Activity, Activity{ID: g.nextEvent, Time: now, ActivityUpdate: update})
}

func (g *execution) finishActivity(state string) {
	if !slices.ContainsFunc(g.info.Activity, func(event Activity) bool { return event.State == running }) {
		return
	}
	g.info.Activity = slices.Clone(g.info.Activity)
	now := time.Now().UnixMilli()
	for i, event := range g.info.Activity {
		if event.State == running {
			g.info.Activity[i].State = state
			g.info.Activity[i].FinishedAt = now
		}
	}
}

func (s *Service) Cancel(id string) (Info, error) {
	g, err := s.lookup(id)
	if err != nil {
		return Info{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.info.State == inReview {
		return g.info, nil
	}
	if g.info.State != running {
		return Info{}, ErrClosedGoal
	}
	if !g.info.StopRequested {
		g.info.StopRequested = true
		g.addEvent(ActivityUpdate{Kind: "status", Message: "Stop requested."})
		g.stop()
		s.record(&g.info)
	}
	return g.info, nil
}

func (s *Service) Review(ctx context.Context, id string) (ReviewResult, error) {
	g, err := s.lookup(id)
	if err != nil {
		return ReviewResult{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.info.State == running {
		return ReviewResult{}, ErrGoalRunning
	}
	if g.info.State != inReview {
		return ReviewResult{}, ErrClosedGoal
	}
	if g.info.ChecksRunning() {
		if g.info.SavedDiff == nil || g.info.SavedDiff.Revision != g.info.Revision {
			return ReviewResult{}, ErrReviewNeeded
		}
		g.reviewed = g.info.Revision
		result := ReviewResult{Proposal: *g.info.SavedDiff, ReviewRevisions: g.info.ReviewRevisions, PreviewCommand: g.info.PreviewCommand, CheckResults: g.info.CheckResults, UpdatedAt: g.info.UpdatedAt}
		if g.info.LocalCommands != nil {
			result.LocalCommands = *g.info.LocalCommands
		}
		return result, nil
	}
	g.reviewed = ""
	proposal, err := g.worktree.Review(ctx, g.info.resultArtifacts()...)
	if err != nil {
		return ReviewResult{}, err
	}
	changed := g.info.Revision != proposal.Revision
	if changed {
		if err := g.clearPreview(); err != nil {
			return ReviewResult{}, err
		}
		g.info.Build = nil
	}
	if err := g.rememberReview(ctx, proposal, false); err != nil {
		return ReviewResult{}, err
	}
	commands := g.detectLocalCommands(ctx, proposal.Revision)
	g.info.setFiles(proposal)
	g.info.SavedDiff = &proposal
	g.captureResult(ctx, proposal)
	g.reviewed = proposal.Revision
	if changed {
		g.info.UpdatedAt = max(g.info.UpdatedAt+1, time.Now().UnixMilli())
		s.automaticChecks(g)
	}
	s.record(&g.info)
	return ReviewResult{Proposal: proposal, ReviewRevisions: g.info.ReviewRevisions, Result: g.info.Result, ResultError: g.info.ResultError, PreviewCommand: commands.Preview.Command, LocalCommands: commands, CheckResults: g.info.CheckResults, UpdatedAt: g.info.UpdatedAt}, nil
}

func (g *execution) detectLocalCommands(ctx context.Context, revision string) analysis.LocalCommands {
	if !g.info.Kind.IsDevelopment() {
		return analysis.LocalCommands{}
	}
	commands, err := analysis.ReviewedCommands(ctx, g.worktree, revision)
	if err != nil {
		log.Printf("detect local commands for %s: %v", g.info.ID, err)
	}
	g.previewRecipe = commands.Preview
	g.info.PreviewCommand = commands.Preview.Command
	g.info.LocalCommands = &commands
	return commands
}

func (info *Info) setFiles(proposal repository.Proposal) {
	info.Revision = proposal.Revision
	info.Files = make([]File, 0, len(proposal.Files))
	for _, file := range proposal.Files {
		info.Files = append(info.Files, File{Path: file.Path, Status: file.Status})
	}
}

func (s *Service) Accept(ctx context.Context, id, revision string, confirmFailedTests bool) (Info, error) {
	g, err := s.lookup(id)
	if err != nil {
		return Info{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if (g.info.State == queued || g.info.State == accepted) && revision == g.reviewed {
		return g.info, nil
	}
	if g.info.State != inReview {
		return Info{}, ErrClosedGoal
	}
	if !g.info.Kind.IsDevelopment() {
		return s.acceptResult(ctx, g, revision)
	}
	if g.info.ChecksRunning() {
		return Info{}, ErrChecksRunning
	}
	if g.reviewed == "" || revision != g.reviewed || len(g.info.Files) == 0 {
		return Info{}, ErrReviewNeeded
	}
	verification := g.info.Verification
	if !confirmFailedTests && (g.info.FailedChecks(revision) ||
		verification != nil && verification.Revision == revision && verification.Status != passed) {
		return Info{}, ErrConfirmTests
	}
	ctx = context.WithoutCancel(ctx)
	if err := g.clearPreview(); err != nil {
		return Info{}, err
	}
	proposal, err := g.worktree.SaveProposal(ctx, id, revision)
	if err != nil {
		return Info{}, err
	}
	g.info.Commit = proposal.Commit
	g.info.ProposalBranch = proposal.Branch
	if err := g.worktree.Remove(ctx); err != nil {
		log.Printf("worktree cleanup after acceptance: %v", err)
		g.info.Warning = "The branch is ready. Trama could not remove the temporary worktree."
		g.worktree.Release()
	} else {
		g.info.WorktreePath, g.info.WorktreeGitDir = "", ""
	}
	return s.finish(g, queued), nil
}

func (info *Info) ApplyProposal(proposal repository.ProposalBranch) {
	info.ProposalBranch = proposal.Branch
	info.Commit = proposal.Commit
	if proposal.Status == repository.ProposalMerged {
		info.State = accepted
	} else {
		info.State = queued
	}
}

func (s *Service) MarkMerged(project *repository.Project, result repository.MergeResult) {
	proposal := result.Proposal
	proposal.Status = repository.ProposalMerged
	apply := func(info *Info) {
		info.ApplyProposal(proposal)
		if result.Commit != "" {
			info.MergeCommit = result.Commit
		}
		info.UpdatedAt = max(info.UpdatedAt+1, time.Now().UnixMilli())
		s.record(info)
	}
	if g, err := s.lookup(proposal.ID); err == nil && g.key == project.RepositoryKey() {
		g.mu.Lock()
		defer g.mu.Unlock()
		apply(&g.info)
	} else if info, err := s.readTask(project.ID(), proposal.ID); err == nil {
		apply(&info)
	}
}

func (s *Service) Discard(ctx context.Context, id string) (Info, error) {
	g, err := s.lookup(id)
	if err != nil {
		return Info{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.info.State == discarded {
		return g.info, nil
	}
	if g.info.State != inReview {
		return Info{}, ErrClosedGoal
	}
	if g.info.ChecksRunning() {
		return Info{}, ErrChecksRunning
	}
	if err := g.clearPreview(); err != nil {
		return Info{}, err
	}
	// Persist the user's discard decision before removing the checkout.
	before := g.info
	g.info.State = discarded
	g.info.SavedDiff = nil
	g.info.ReviewComments = withoutDrafts(g.info.ReviewComments)
	if err := s.record(&g.info); err != nil {
		g.info = before
		return Info{}, err
	}
	if err := g.worktree.Remove(context.WithoutCancel(ctx)); err != nil {
		g.info = before
		s.record(&g.info)
		return Info{}, err
	}
	g.info.WorktreePath, g.info.WorktreeGitDir = "", ""
	g.forgetReviewTrees(context.WithoutCancel(ctx))
	g.reviewed = ""
	return s.finish(g, discarded), nil
}

func (s *Service) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.mu.Unlock()
	s.stopRuns()
	s.starts.Wait()
	s.runs.Wait()
	s.mu.Lock()
	goals := make([]*execution, 0, len(s.goals))
	for _, g := range s.goals {
		goals = append(goals, g)
	}
	s.mu.Unlock()
	for _, g := range goals {
		g.mu.Lock()
		if g.worktree == nil {
			g.mu.Unlock()
			continue
		}
		if err := g.clearPreview(); err != nil {
			log.Printf("preview cleanup: %v", err)
		}
		if g.info.State == inReview {
			s.record(&g.info)
		}
		g.worktree.Release()
		g.mu.Unlock()
	}
}

func (s *Service) lookup(id string) (*execution, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.goals[id]; g != nil {
		return g, nil
	}
	return nil, ErrUnknownGoal
}

func (s *Service) finish(g *execution, state string) Info {
	g.info.State = state
	g.info.SavedDiff = nil
	g.info.ReviewComments = withoutDrafts(g.info.ReviewComments)
	g.info.UpdatedAt = max(g.info.UpdatedAt+1, time.Now().UnixMilli())
	s.record(&g.info)
	return g.info
}

func (s *Service) Revise(ctx context.Context, id, revision, message string, draftIDs []string) (Info, error) {
	message, err := validatePrompt(message)
	if err != nil {
		return Info{}, err
	}
	g, err := s.lookup(id)
	if err != nil {
		return Info{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.checkRevision(ctx, revision); err != nil {
		return Info{}, err
	}
	comments, err := g.sentComments(revision, draftIDs)
	if err != nil {
		return Info{}, err
	}
	return s.rerun(g, message, comments)
}

func (s *Service) Restart(ctx context.Context, id string) (Info, error) {
	g, err := s.lookup(id)
	if err != nil {
		return Info{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.info.State == running {
		return Info{}, ErrGoalRunning
	}
	if g.info.State != inReview {
		return Info{}, ErrClosedGoal
	}
	if g.info.ChecksRunning() {
		return Info{}, ErrChecksRunning
	}
	if _, err := g.worktree.Tree(ctx, g.info.resultArtifacts()...); err != nil {
		return Info{}, err
	}
	return s.rerun(g, "", g.info.ReviewComments)
}

// rerun is called with the execution locked, after validating its worktree.
func (s *Service) rerun(g *execution, message string, comments []ReviewComment) (Info, error) {
	if g.runner == nil {
		var config ExecutionSettings
		if g.info.Execution != nil {
			config = *g.info.Execution
		}
		if err := config.normalize(g.info.AgentID); err != nil {
			return Info{}, err
		}
		runner, _, err := s.taskRunner(g.project, g.info.AgentID, g.info.SkillID, config, g.info.Kind)
		if err != nil {
			return Info{}, err
		}
		g.runner = runner
	}
	if err := g.clearPreview(); err != nil {
		return Info{}, err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return Info{}, ErrServiceClosed
	}
	s.runs.Add(1)
	s.mu.Unlock()
	before, beforeReviewed, beforeRecipe, beforeEvent, beforeStop := g.info, g.reviewed, g.previewRecipe, g.nextEvent, g.stop
	runCtx, stop := context.WithCancel(s.runContext)
	g.stop = stop
	g.reviewed = ""
	g.info.Revision = ""
	g.info.Files = nil
	g.info.Result = nil
	g.info.ResultError = ""
	g.info.Verification = nil
	g.info.Build = nil
	g.info.PreviewCommand = ""
	g.info.LocalCommands = nil
	g.previewRecipe = analysis.PreviewRecipe{}
	g.info.StopRequested = false
	// CLI item identifiers are local to a single agent invocation.
	g.info.Activity = slices.Clone(g.info.Activity)
	for i := range g.info.Activity {
		g.info.Activity[i].itemID = ""
	}
	g.info.State, g.info.Outcome = running, running
	g.info.Warning = ""
	g.info.ReviewComments = comments
	if message == "" {
		g.addEvent(ActivityUpdate{Kind: "status", Message: "Agent restarted in the existing worktree."})
		g.info.Summary = "Continuing the proposal."
	} else {
		g.info.Feedback = append(slices.Clone(g.info.Feedback), ReviewRound{Summary: g.info.Summary, Feedback: message})
		g.addEvent(ActivityUpdate{Kind: "status", Message: "Review feedback: " + message})
		g.info.Summary = "Revising the proposal."
	}
	if err := s.record(&g.info); err != nil {
		stop()
		s.runs.Done()
		g.info, g.reviewed, g.previewRecipe, g.nextEvent, g.stop = before, beforeReviewed, beforeRecipe, beforeEvent, beforeStop
		return Info{}, err
	}
	go func() {
		defer s.runs.Done()
		s.run(runCtx, g, g.runner, message == "")
	}()
	return g.info, nil
}

func (g *execution) checkRevision(ctx context.Context, revision string) error {
	if g.info.State != inReview {
		return ErrClosedGoal
	}
	if g.info.ChecksRunning() {
		return ErrChecksRunning
	}
	if revision == "" || revision != g.reviewed {
		return ErrReviewNeeded
	}
	tree, err := g.worktree.Tree(ctx, g.info.resultArtifacts()...)
	if err != nil {
		return err
	}
	if tree != revision {
		return repository.ErrProposalChanged
	}
	return nil
}
