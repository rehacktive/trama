package goal

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"trama/core/internal/projectdata"
)

type RoutingProfile string

const (
	RoutingEconomy  RoutingProfile = "economy"
	RoutingBalanced RoutingProfile = "balanced"
	RoutingQuality  RoutingProfile = "quality"
)

var ErrInvalidRoutingProfile = errors.New("choose Economy, Balanced or Quality")

func (p RoutingProfile) valid() bool {
	return p == RoutingEconomy || p == RoutingBalanced || p == RoutingQuality
}

func loadRoutingProfile(dataRoot string) RoutingProfile {
	raw, err := os.ReadFile(filepath.Join(dataRoot, "ModelRouting.json"))
	if errors.Is(err, os.ErrNotExist) {
		return RoutingBalanced
	}
	var settings struct {
		Profile RoutingProfile `json:"profile"`
	}
	if err != nil || json.Unmarshal(raw, &settings) != nil || !settings.Profile.valid() {
		log.Printf("could not load the saved routing profile; using Balanced")
		return RoutingBalanced
	}
	return settings.Profile
}

func saveRoutingProfile(dataRoot string, profile RoutingProfile) error {
	raw, err := json.MarshalIndent(struct {
		Profile RoutingProfile `json:"profile"`
	}{Profile: profile}, "", "  ")
	if err != nil {
		return err
	}
	return projectdata.Write(filepath.Join(dataRoot, "ModelRouting.json"), append(raw, '\n'), true)
}

type modelTier string

const (
	tierFast     modelTier = "fast"
	tierBalanced modelTier = "balanced"
	tierAdvanced modelTier = "advanced"
	tierVisual   modelTier = "visual"
)

type routingCatalog map[modelTier]string

func routingModels(agent string) routingCatalog {
	if agent == "claude" {
		// Native aliases also resolve to the configured models on Bedrock.
		return routingCatalog{tierFast: "haiku", tierBalanced: "sonnet", tierAdvanced: "opus"}
	}
	if models, available := codexRoutingModels(); available {
		return models
	}
	return routingCatalog{
		tierFast: "gpt-6-luna", tierBalanced: "gpt-6.2-sol",
		tierAdvanced: "gpt-6.3-astra", tierVisual: "gpt-6.1-terra",
	}
}

func codexModelTier(slug string) modelTier {
	if !strings.HasPrefix(slug, "gpt-") {
		return ""
	}
	switch {
	case strings.HasSuffix(slug, "-luna"):
		return tierFast
	case strings.HasSuffix(slug, "-sol"):
		return tierBalanced
	case strings.HasSuffix(slug, "-astra"):
		return tierAdvanced
	case strings.HasSuffix(slug, "-terra"):
		return tierVisual
	}
	return ""
}

// Keep the preferred visible model in each family, using the CLI catalog's
// priority and list order. Older generations never compete as separate options.
func codexRoutingModels() (routingCatalog, bool) {
	directory := os.Getenv("CODEX_HOME")
	if directory == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, false
		}
		directory = filepath.Join(home, ".codex")
	}
	file, err := os.Open(filepath.Join(directory, "models_cache.json"))
	if err != nil {
		return nil, false
	}
	defer file.Close()
	var catalog struct {
		Models []struct {
			Slug           string `json:"slug"`
			Visibility     string `json:"visibility"`
			SupportedInAPI bool   `json:"supported_in_api"`
			Priority       *int   `json:"priority"`
		} `json:"models"`
	}
	if json.NewDecoder(io.LimitReader(file, 8<<20)).Decode(&catalog) != nil {
		return nil, false
	}
	models := make(routingCatalog)
	priorities := make(map[modelTier]int)
	available := false
	for i, model := range catalog.Models {
		if model.Visibility != "list" || !model.SupportedInAPI || !modelID.MatchString(model.Slug) {
			continue
		}
		available = true
		tier := codexModelTier(model.Slug)
		if tier == "" {
			continue
		}
		priority := 10000 + i
		if model.Priority != nil {
			priority = *model.Priority
		}
		if previous, ok := priorities[tier]; !ok || priority < previous {
			models[tier], priorities[tier] = model.Slug, priority
		}
	}
	return models, available
}

// Prefer the requested tier, falling back only to a model available to the
// selected provider.
func (catalog routingCatalog) selectTier(tier modelTier) (string, modelTier) {
	for _, candidate := range []modelTier{tier, tierBalanced, tierAdvanced, tierFast, tierVisual} {
		if model := catalog[candidate]; model != "" {
			return model, candidate
		}
	}
	return "", ""
}

type routingClassification struct {
	complexity string
	confidence float64
	simple     float64
	complex    float64
	critical   float64
	visual     float64
}

func (p RoutingProfile) preferredTier(class routingClassification, catalog routingCatalog) modelTier {
	// Critical changes require the strongest available model in every profile.
	if class.critical >= 0.70 {
		return tierAdvanced
	}
	if class.visual >= 0.70 && catalog[tierVisual] != "" {
		return tierVisual
	}
	fastThreshold, advancedThreshold := 0.70, 0.65
	switch p {
	case RoutingEconomy:
		fastThreshold, advancedThreshold = 0.50, 0.85
	case RoutingQuality:
		advancedThreshold = 0.35
	}
	if class.complex >= advancedThreshold {
		return tierAdvanced
	}
	// Quality uses the balanced model even for clearly simple assignments.
	if p != RoutingQuality && class.simple >= fastThreshold {
		return tierFast
	}
	return tierBalanced
}

func (p RoutingProfile) fallbackTier() modelTier {
	if p == RoutingQuality {
		return tierAdvanced
	}
	return tierBalanced
}
