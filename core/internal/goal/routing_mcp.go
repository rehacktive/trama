package goal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

const routingServerName = "trama_router"
const routingToolName = "select_model"
const routingTool = "mcp__" + routingServerName + "__" + routingToolName

const routingInstructions = `Before every subagent delegation, including reviews, exploration and nested delegations, call the Trama model router's select_model tool with the concrete assignment you are about to delegate and a short label for it. Use its returned model exactly as the model parameter of the native spawn_agent or Agent tool. Use a fresh subagent with that model. For Codex use fork_turns="none" when available, and for Claude Code avoid the fork subagent type. If the router is unavailable or returns an empty model, omit the model parameter and let the CLI select its default. Repeat the routing call independently for each assignment. Tell any subagent that delegates further to follow the same procedure.`

type routingTaskKey struct{}

func routingTask(ctx context.Context, prompt string) string {
	if task, ok := ctx.Value(routingTaskKey{}).(string); ok {
		return task
	}
	return prompt
}

func prepareModelRouting(ctx context.Context, router modelRouter, prompt string, emit func(ActivityUpdate)) (ModelSettings, string, func()) {
	if router.key == "" {
		return ModelSettings{}, "", func() {}
	}
	task := routingTask(ctx, prompt)
	decision := router.route(ctx, task, "Complete the task objective as the primary worker, delegating only when needed.", "Primary agent", emit)
	model := ModelSettings{Model: decision.Model}
	if ctx.Err() != nil {
		return model, "", func() {}
	}
	url, closeRouter, err := startRoutingMCP(ctx, router, task, emit)
	if err != nil {
		emit(ActivityUpdate{Kind: "routing", Message: "Subagent routing unavailable", Detail: "Using native provider defaults."})
		return model, "", func() {}
	}
	return model, url, closeRouter
}

// The daemon serves one stateless MCP endpoint per run. Its unguessable path
// scopes access to this task and the API key remains in the daemon process.
func startRoutingMCP(ctx context.Context, router modelRouter, task string, emit func(ActivityUpdate)) (string, func(), error) {
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	path := "/" + hex.EncodeToString(token[:])
	mux := http.NewServeMux()
	mux.Handle(path, routingMCP{router: router, task: task, emit: emit})
	ctx, cancel := context.WithCancel(ctx)
	server := &http.Server{
		Handler: mux, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: routingTimeout + 5*time.Second, IdleTimeout: 15 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	go server.Serve(listener)
	return "http://" + listener.Addr().String() + path, func() {
		cancel()
		shutdownCtx, stop := context.WithTimeout(context.Background(), routingTimeout+time.Second)
		defer stop()
		if server.Shutdown(shutdownCtx) != nil {
			_ = server.Close()
		}
	}, nil
}

type routingMCP struct {
	router modelRouter
	task   string
	emit   func(ActivityUpdate)
}

func (server routingMCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The endpoint is intended for native CLI clients, never browser origins.
	if r.Header.Get("Origin") != "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&request); err != nil || request.JSONRPC != "2.0" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(request.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	response := map[string]any{"jsonrpc": "2.0", "id": request.ID}
	var result any
	switch request.Method {
	case "initialize":
		var init struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(request.Params, &init)
		version := init.ProtocolVersion
		switch version {
		case "2025-03-26", "2025-06-18", "2025-11-25":
		default:
			version = "2025-11-25"
		}
		result = map[string]any{
			"protocolVersion": version, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]string{"name": routingServerName, "version": "1.0"}, "instructions": routingInstructions,
		}
	case "ping":
		result = map[string]any{}
	case "tools/list":
		result = map[string]any{"tools": []any{map[string]any{
			"name": routingToolName, "description": "Use Jev to select the most suitable execution model for one delegated assignment. Call before spawning each subagent.",
			"annotations": map[string]bool{"readOnlyHint": true, "openWorldHint": true},
			"inputSchema": map[string]any{"type": "object", "required": []string{"assignment", "label"}, "additionalProperties": false,
				"properties": map[string]any{
					"assignment": map[string]string{"type": "string", "description": "The concrete prompt you will delegate, including its scope and constraints."},
					"label":      map[string]string{"type": "string", "description": "A short name describing the delegated task for Trama activity."},
				}},
		}}}
	case "tools/call":
		var call struct {
			Name      string `json:"name"`
			Arguments struct {
				Assignment string `json:"assignment"`
				Label      string `json:"label"`
			} `json:"arguments"`
		}
		if json.Unmarshal(request.Params, &call) != nil || call.Name != routingToolName || strings.TrimSpace(call.Arguments.Assignment) == "" {
			response["error"] = map[string]any{"code": -32602, "message": "Expected a non-empty subagent assignment."}
			break
		}
		target := "Subagent"
		if label := displayText(strings.Join(strings.Fields(call.Arguments.Label), " "), 96); label != "" {
			target += " · " + label
		}
		decision := server.router.route(r.Context(), server.task, call.Arguments.Assignment, target, server.emit)
		encoded, _ := json.Marshal(decision)
		result = map[string]any{"content": []any{map[string]string{"type": "text", "text": string(encoded)}}}
	default:
		response["error"] = map[string]any{"code": -32601, "message": fmt.Sprintf("Unknown method %q", request.Method)}
	}
	if result != nil {
		response["result"] = result
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(response)
}
