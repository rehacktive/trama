package goal

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

type routingTransport func(*http.Request) (*http.Response, error)

func (transport routingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func testRoutingModel(t *testing.T, agent, primary, delegated string) modelRouter {
	t.Helper()
	router := newModelRouter("fake-test-key", agent, RoutingBalanced)
	balanced := "gpt-6.2-sol"
	if agent == "claude" {
		balanced = "sonnet"
	}
	router.models = routingCatalog{tierAdvanced: primary, tierFast: delegated, tierBalanced: balanced}
	router.client.Transport = routingTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.String() != typeSafeEndpoint || request.Method != http.MethodPost || request.Header.Get("Authorization") != "Bearer fake-test-key" {
			t.Errorf("unexpected TypeSafe request")
		}
		var input struct {
			Model     string            `json:"model"`
			State     map[string]string `json:"state"`
			Questions map[string]struct {
				Type     string            `json:"type"`
				Criteria map[string]string `json:"criteria"`
			} `json:"questions"`
		}
		if err := json.NewDecoder(request.Body).Decode(&input); err != nil {
			return nil, err
		}
		question := input.Questions["complexity"]
		if input.Model != "jev-latest" || input.State["provider"] != agent || input.State["task"] != "Fix a complicated bug" ||
			question.Type != "choice" || len(question.Criteria) != 3 || input.Questions["critical"].Type != "noul" {
			t.Errorf("unexpected TypeSafe request: %+v", input)
		}
		classification, simple, complex := "complex", 0.03, 0.92
		switch input.State["assignment"] {
		case "Find the relevant test":
			classification, simple, complex = "simple", 0.92, 0.03
		case "Invent a model":
			classification = "unknown"
		}
		result := fmt.Sprintf(`{"answers":{"complexity":{"type":"choice","choice":%q,"confidence":0.91,"probabilities":{"simple":%.2f,"routine":0.05,"complex":%.2f}},"critical":{"type":"noul","noul":0.1}}}`,
			classification, simple, complex)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(result))}, nil
	})
	return router
}

func TestJevSelectsModelForEachAssignment(t *testing.T) {
	router := testRoutingModel(t, "claude", "opus", "haiku")
	var events []ActivityUpdate
	emit := func(event ActivityUpdate) { events = append(events, event) }
	primary := router.route(context.Background(), "Fix a complicated bug", "Implement the fix", "Primary agent", emit)
	if primary.Model != "opus" || primary.Confidence != .91 {
		t.Fatalf("unexpected primary model: %+v", primary)
	}
	server := routingMCP{router: router, task: "Fix a complicated bug", emit: emit}
	call := func(assignment string) routingDecision {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"select_model","arguments":{"assignment":%q,"label":"Test review"}}}`, assignment)))
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		var result struct {
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || len(result.Result.Content) != 1 {
			t.Fatalf("invalid MCP result: %s", response.Body.String())
		}
		var decision routingDecision
		if err := json.Unmarshal([]byte(result.Result.Content[0].Text), &decision); err != nil {
			t.Fatal(err)
		}
		return decision
	}
	if decision := call("Find the relevant test"); decision.Model != "haiku" {
		t.Fatalf("unexpected exploration model: %+v", decision)
	}
	if decision := call("Review the complex fix"); decision.Model != "opus" {
		t.Fatalf("unexpected review model: %+v", decision)
	}
	if decision := call("Invent a model"); decision.Model != "sonnet" {
		t.Fatalf("invalid classification should use the balanced fallback: %+v", decision)
	}
	if len(events) != 4 || events[1].RequestedModel != "haiku" || events[2].RequestedModel != "opus" || !strings.Contains(events[3].Detail, "profile fallback") {
		t.Fatalf("unexpected routing activity: %+v", events)
	}
}

func TestJevFallsBackWhenUnavailable(t *testing.T) {
	for _, profile := range []RoutingProfile{RoutingEconomy, RoutingBalanced, RoutingQuality} {
		router := newModelRouter("fake-test-key", "claude", profile)
		router.client.Transport = routingTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader("private diagnostic"))}, nil
		})
		decision := router.route(context.Background(), "Fix a bug", "Implement", "Primary agent", func(event ActivityUpdate) {
			if !strings.Contains(event.Detail, "HTTP 429") || strings.Contains(event.Detail, "private diagnostic") {
				t.Fatalf("unexpected fallback detail: %+v", event)
			}
		})
		want := "sonnet"
		if profile == RoutingQuality {
			want = "opus"
		}
		if decision.Model != want || decision.Profile != profile {
			t.Fatalf("unexpected model for %s: %+v", profile, decision)
		}
	}
}

func TestJevClassifiesVisualAssignmentsInOneRequest(t *testing.T) {
	router := newModelRouter("fake-test-key", "codex", RoutingBalanced)
	router.models = routingCatalog{tierFast: "luna", tierBalanced: "sol", tierAdvanced: "astra", tierVisual: "terra"}
	router.client.Transport = routingTransport(func(request *http.Request) (*http.Response, error) {
		var input struct {
			Questions map[string]struct {
				Type string `json:"type"`
			} `json:"questions"`
		}
		if err := json.NewDecoder(request.Body).Decode(&input); err != nil {
			return nil, err
		}
		if len(input.Questions) != 3 || input.Questions["visual"].Type != "noul" {
			t.Errorf("missing visual question: %+v", input)
		}
		const result = `{"answers":{
			"complexity":{"type":"choice","choice":"routine","confidence":0.65,"probabilities":{"simple":0.10,"routine":0.80,"complex":0.10}},
			"critical":{"type":"noul","noul":0.05},
			"visual":{"type":"noul","noul":0.92}
		}}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(result))}, nil
	})
	decision, err := router.selectModel(context.Background(), "Update a web UI", "Inspect its layout in a browser")
	if err != nil || decision.Model != "terra" || decision.Tier != tierVisual {
		t.Fatalf("unexpected visual model: %+v, %v", decision, err)
	}
}

func TestRoutingProfilesUseDifferentThresholds(t *testing.T) {
	catalog := routingCatalog{tierFast: "luna", tierBalanced: "sol", tierAdvanced: "astra", tierVisual: "terra"}
	cases := []struct {
		name  string
		class routingClassification
		want  [3]modelTier
	}{
		{"simple but uncertain", routingClassification{simple: 0.60, complex: 0.10}, [3]modelTier{tierFast, tierBalanced, tierBalanced}},
		{"clearly simple", routingClassification{simple: 0.90, complex: 0.03}, [3]modelTier{tierFast, tierFast, tierBalanced}},
		{"routine with some complexity", routingClassification{simple: 0.10, complex: 0.40}, [3]modelTier{tierBalanced, tierBalanced, tierAdvanced}},
		{"ambiguous assignment", routingClassification{simple: 0.33, complex: 0.33}, [3]modelTier{tierBalanced, tierBalanced, tierBalanced}},
		{"probably complex", routingClassification{simple: 0.05, complex: 0.75}, [3]modelTier{tierBalanced, tierAdvanced, tierAdvanced}},
		{"clearly complex", routingClassification{simple: 0.03, complex: 0.90}, [3]modelTier{tierAdvanced, tierAdvanced, tierAdvanced}},
		{"critical", routingClassification{simple: 0.90, critical: 0.80}, [3]modelTier{tierAdvanced, tierAdvanced, tierAdvanced}},
		{"visual", routingClassification{simple: 0.55, visual: 0.80}, [3]modelTier{tierVisual, tierVisual, tierVisual}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			for i, profile := range []RoutingProfile{RoutingEconomy, RoutingBalanced, RoutingQuality} {
				if got := profile.preferredTier(tt.class, catalog); got != tt.want[i] {
					t.Errorf("%s selected %s, want %s", profile, got, tt.want[i])
				}
			}
		})
	}
}

func TestCodexRoutingCatalogPrefersOneModelPerFamily(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("CODEX_HOME", directory)
	fixture := `{"models":[
		{"slug":"gpt-6.2-astra","visibility":"list","supported_in_api":true,"priority":2},
		{"slug":"gpt-6.3-astra","visibility":"list","supported_in_api":true,"priority":1},
		{"slug":"gpt-6.2-sol","visibility":"list","supported_in_api":true,"priority":3},
		{"slug":"gpt-6.3-sol","visibility":"hidden","supported_in_api":true,"priority":1},
		{"slug":"gpt-6-luna","visibility":"list","supported_in_api":true,"priority":4},
		{"slug":"gpt-7-luna","visibility":"list","supported_in_api":false,"priority":1}
	]}`
	if err := os.WriteFile(filepath.Join(directory, "models_cache.json"), []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	catalog := routingModels("codex")
	if len(catalog) != 3 || catalog[tierAdvanced] != "gpt-6.3-astra" ||
		catalog[tierBalanced] != "gpt-6.2-sol" || catalog[tierFast] != "gpt-6-luna" {
		t.Fatalf("unexpected model families: %v", catalog)
	}
}

func TestJevRoutingThroughNativeRunners(t *testing.T) {
	t.Setenv("TYPESAFE_API_KEY", "fake-test-key")
	for _, agent := range []string{"codex", "claude"} {
		t.Run(agent, func(t *testing.T) {
			primary, delegated := "gpt-6.3-astra", "gpt-6-luna"
			if agent == "claude" {
				primary, delegated = "opus", "haiku"
			}
			router := testRoutingModel(t, agent, primary, delegated)
			directory := t.TempDir()
			cli := filepath.Join(t.TempDir(), agent)
			script := `#!/bin/sh
set -eu
[ -z "${TYPESAFE_API_KEY:-}" ]
case "$(cat)" in *'select_model tool'*) ;; *) exit 1 ;; esac
url=
for arg in "$@"; do
  case "$arg" in
    mcp_servers.trama_router.url=*) url=${arg#*=}; url=${url#\"}; url=${url%\"} ;;
    *'"mcpServers"'*) url=$(printf '%s' "$arg" | sed -n 's/.*"url":"\([^"]*\)".*/\1/p') ;;
  esac
done
[ -n "$url" ]
response=$(curl --noproxy '*' --max-time 5 -fsS -H 'Content-Type: application/json' -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"select_model","arguments":{"assignment":"Find the relevant test","label":"Find tests"}}}' "$url")
case "$response" in *'` + delegated + `'*) ;; *) exit 1 ;; esac
`
			var runner Runner
			if agent == "codex" {
				script += `case "$*" in *'model="` + primary + `"'*) ;; *) exit 1 ;; esac
printf '%s\n' '{"type":"turn.started","model":"` + primary + `"}' '{"type":"item.completed","item":{"type":"agent_message","text":"done"}}' '{"type":"turn.completed"}'
`
				runner = CodexRunner{Executable: cli, execution: ExecutionSettings{Automatic: true}, router: func() modelRouter { return router }}
			} else {
				script += `case "$*" in *'--model ` + primary + `'*) ;; *) exit 1 ;; esac
printf '%s\n' '{"type":"system","subtype":"init","model":"` + primary + `"}' '{"type":"result","subtype":"success","result":"done"}'
`
				runner = claudeRunner{executable: cli, execution: ExecutionSettings{Automatic: true}, router: func() modelRouter { return router }}
			}
			if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			var events []ActivityUpdate
			// MCP calls and the CLI stream can emit concurrently.
			var mu sync.Mutex
			_, err := runner.Run(context.Background(), directory, "Fix a complicated bug", func(event ActivityUpdate) {
				mu.Lock()
				defer mu.Unlock()
				events = append(events, event)
			})
			if err != nil {
				t.Fatalf("runner failed: %v, activity: %+v", err, events)
			}
			var selections []string
			for _, event := range events {
				if event.Kind == "routing" {
					selections = append(selections, event.RequestedModel)
				}
			}
			if !slices.Equal(selections, []string{primary, delegated}) {
				t.Fatalf("unexpected selections: %v", selections)
			}
		})
	}
}

func TestAutomaticExecutionPolicyAndLegacySettings(t *testing.T) {
	t.Setenv("TYPESAFE_API_KEY", "")
	service := New(DemoRunner{}, t.TempDir())
	t.Cleanup(service.Close)
	const project = "project"
	config, err := service.TaskExecution(project, "codex", "", nil)
	if err != nil || !config.Automatic {
		t.Fatalf("new task is not automatic: %+v, %v", config, err)
	}
	legacy := ExecutionSettings{Primary: ModelSettings{Model: "gpt-6.2-sol"}}
	if _, err := service.SaveExecutionProfile(project, ExecutionProfile{Codex: legacy}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetRoutingAPIKey("fake-test-key"); err != nil {
		t.Fatal(err)
	}
	config, err = service.TaskExecution(project, "codex", "", nil)
	if err != nil || config != (ExecutionSettings{Automatic: true}) {
		t.Fatalf("routing did not replace legacy defaults: %+v, %v", config, err)
	}
	config, err = service.TaskExecution(project, "codex", "", &legacy)
	if err != nil || config != legacy {
		t.Fatalf("explicit legacy settings were lost: %+v, %v", config, err)
	}
}
