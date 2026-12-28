package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/wax0629/cangting-agent/internal/guard"
	"github.com/wax0629/eri/pkg/core"
	"github.com/wax0629/eri/pkg/core/model"
)

// Provider identifiers, built-in model IDs, and environment variable names for server-managed models.
const (
	ProviderIDGemini   = "gemini"
	ProviderIDDeepSeek = "deepseek"

	DefaultDeepSeekBaseURL = "https://api.deepseek.com"

	ModelIDGeminiHelium     = "gemini-helium"
	ModelIDGemini4Neon      = "gemini-4-neon"
	ModelIDGemini4Carbon    = "gemini-4-carbon"
	ModelIDDeepSeekFlash    = "deepseek-flash"
	ModelIDDeepSeekV4Pro    = "deepseek-v4-pro"
	ModelIDDeepSeekChat     = "deepseek-chat"
	ModelIDDeepSeekReasoner = "deepseek-reasoner"

	DefaultGeminiModelRef   = ProviderIDGemini + "/" + ModelIDGeminiHelium
	DefaultDeepSeekModelRef = ProviderIDDeepSeek + "/" + ModelIDDeepSeekFlash

	//nolint:gosec // Environment variable name, not a credential value.
	EnvGeminiAPIKey  = "GEMINI_API_KEY"
	EnvGeminiBaseURL = "GEMINI_BASE_URL"
	//nolint:gosec // Environment variable name, not a credential value.
	EnvDeepSeekAPIKey  = "DEEPSEEK_API_KEY"
	EnvDeepSeekBaseURL = "DEEPSEEK_BASE_URL"
	EnvDefaultModel    = "CANGTING_DEFAULT_MODEL"
	EnvFirewallModel   = "CANGTING_FIREWALL_MODEL"
)

const (
	//nolint:gosec // HTTP header name constant, not a credential value.
	mdlHeaderGoogAPIKey            = "x-goog-api-key"
	mdlModelsFileName              = "models.json"
	mdlMaxModelsFileBytes          = 4 << 20
	mdlFallbackFirewallID          = "firewall/reviewer"
	mdlGeminiContextWindow         = 1048576
	mdlGeminiMaxOutput             = 65536
	mdlDeepSeekV4ContextWindow     = 1048576
	mdlDeepSeekV4MaxOutput         = 65536
	mdlDeepSeekLegacyContext       = 131072
	mdlDeepSeekLegacyChatOutput    = 8192
	mdlDeepSeekLegacyReasOutput    = 65536
	mdlStreamResponseHeaderTimeout = 3 * time.Minute
	mdlStreamIdleTimeout           = 3 * time.Minute
)

var (
	// ErrModelUnavailable indicates no usable LLM provider is currently configured for inference.
	ErrModelUnavailable = errors.New("agent: model provider unavailable")
	// ErrInvalidModel indicates the requested model reference is not registered or has no available provider.
	ErrInvalidModel = errors.New("agent: model is not registered or unavailable")
)

// ModelInfo exposes non-sensitive display metadata for a registered selectable model.
type ModelInfo struct {
	Ref              string `json:"ref"`
	ProviderID       string `json:"provider_id"`
	ModelID          string `json:"model_id"`
	DisplayName      string `json:"display_name"`
	IsDefault        bool   `json:"is_default"`
	IsFirewall       bool   `json:"is_firewall"`
	SupportsThinking bool   `json:"supports_thinking"`
	SupportsTools    bool   `json:"supports_tools"`
	ContextWindow    int    `json:"context_window,omitempty"`
	MaxOutput        int    `json:"max_output,omitempty"`
}

type mdlAssembly struct {
	modelsConfig  model.ModelsConfig
	providers     map[string]model.Provider
	defaultModel  string
	firewallModel string
	modelInfos    []ModelInfo
	reviewer      guard.Reviewer
}

type mdlWireObserverProvider struct {
	inner     model.Provider
	observers []model.WireObserver
}

func (p *mdlWireObserverProvider) Name() string {
	return p.inner.Name()
}

func (p *mdlWireObserverProvider) Stream(ctx context.Context, req *model.GenerateRequest) (<-chan model.StreamEvent, error) {
	obsCtx := ctx
	if obsCtx == nil {
		obsCtx = context.Background()
	}
	for _, obs := range p.observers {
		if obs != nil {
			obsCtx = model.WithWireObserver(obsCtx, obs)
		}
	}
	return p.inner.Stream(obsCtx, req)
}

func mdlAssembleModels(cfg Config, dataDir string) (*mdlAssembly, error) {
	lookupEnv := mdlResolveEnvLookup(cfg)
	geminiKey := mdlResolveConfigValue(cfg.GeminiAPIKey, EnvGeminiAPIKey, lookupEnv)
	geminiBaseURL := mdlResolveConfigValue(cfg.GeminiBaseURL, EnvGeminiBaseURL, lookupEnv)
	deepSeekKey := mdlResolveConfigValue(cfg.DeepSeekAPIKey, EnvDeepSeekAPIKey, lookupEnv)
	deepSeekBaseURL := mdlResolveConfigValue(cfg.DeepSeekBaseURL, EnvDeepSeekBaseURL, lookupEnv)
	explicitDefault := mdlResolveConfigValue(cfg.DefaultModel, EnvDefaultModel, lookupEnv)
	explicitFirewall := mdlResolveConfigValue(cfg.FirewallModel, EnvFirewallModel, lookupEnv)

	fileCfg, hasFileCfg, err := mdlLoadOptionalModelsFile(cfg.ModelsFile, dataDir)
	if err != nil {
		return nil, err
	}

	providers, err := mdlCloneProviderOverrides(cfg.Providers)
	if err != nil {
		return nil, err
	}

	streamCfg := model.StreamClientConfig{
		ResponseHeaderTimeout: mdlStreamResponseHeaderTimeout,
		IdleTimeout:           mdlStreamIdleTimeout,
	}

	hasDualBuiltIn := geminiKey != "" && deepSeekKey != "" &&
		providers[ProviderIDGemini] == nil && providers[ProviderIDDeepSeek] == nil

	effectiveGeminiBase := cmp.Or(geminiBaseURL, mdlFileProviderBaseURL(fileCfg, ProviderIDGemini), model.DefaultGeminiBaseURL)
	if geminiKey != "" && providers[ProviderIDGemini] == nil {
		base := model.NewGeminiProvider(
			model.WithGeminiName(ProviderIDGemini),
			model.WithGeminiBaseURL(effectiveGeminiBase),
			model.WithGeminiAuth(model.NewAPIKeyAuthProvider(mdlHeaderGoogAPIKey, geminiKey)),
			model.WithGeminiStreamClient(streamCfg),
		)
		if hasDualBuiltIn {
			providers[ProviderIDGemini] = model.NewRetryProvider(
				base,
				model.WithMaxRetries(mdlFallbackPrimaryMaxRetries),
				model.WithRetryBaseDelay(mdlFallbackPrimaryBaseDelay),
				model.WithMaxRetryDelay(mdlFallbackPrimaryMaxDelay),
			)
		} else {
			providers[ProviderIDGemini] = model.NewRetryProvider(base)
		}
	}

	effectiveDeepSeekBase := cmp.Or(deepSeekBaseURL, mdlFileProviderBaseURL(fileCfg, ProviderIDDeepSeek), DefaultDeepSeekBaseURL)
	if deepSeekKey != "" && providers[ProviderIDDeepSeek] == nil {
		base := model.NewOpenAICompletionsProvider(model.OpenAICompletionsConfig{
			Name:         ProviderIDDeepSeek,
			BaseURL:      effectiveDeepSeekBase,
			Auth:         model.NewBearerAuthProvider(deepSeekKey),
			Compat:       mdlDeepSeekCompat(),
			StreamConfig: streamCfg,
		})
		providers[ProviderIDDeepSeek] = model.NewRetryProvider(base)
	}

	assembled := model.ModelsConfig{
		Version:   model.CurrentModelsConfigVersion,
		Favorites: []string{},
		Providers: make(map[string]model.ProviderConfig),
	}

	if geminiKey != "" || providers[ProviderIDGemini] != nil {
		assembled.Providers[ProviderIDGemini] = mdlBuiltInGeminiProvider(effectiveGeminiBase)
	}
	if deepSeekKey != "" || providers[ProviderIDDeepSeek] != nil {
		includeLegacy := mdlUsesLegacyDeepSeekAlias(explicitDefault) || mdlUsesLegacyDeepSeekAlias(explicitFirewall)
		assembled.Providers[ProviderIDDeepSeek] = mdlBuiltInDeepSeekProvider(effectiveDeepSeekBase, includeLegacy)
	}

	if hasFileCfg {
		mdlOverlayFileConfig(&assembled, fileCfg, providers, geminiBaseURL, deepSeekBaseURL)
	}
	if err := mdlOverlayCustomSpecs(&assembled, cfg.Models, providers); err != nil {
		return nil, err
	}
	if err := assembled.Validate(); err != nil {
		return nil, fmt.Errorf("agent: invalid assembled models config: %w", err)
	}

	if hasDualBuiltIn {
		if fallbackSpec, ok := mdlLookupSpec(assembled, DefaultDeepSeekModelRef); ok {
			providers[ProviderIDGemini] = mdlNewFallbackProvider(
				providers[ProviderIDGemini],
				providers[ProviderIDDeepSeek],
				fallbackSpec,
			)
		}
	}

	defaultModel, err := mdlSelectDefaultModel(assembled, explicitDefault, cfg.Models)
	if err != nil {
		return nil, err
	}

	firewallModel, fwSpec, hasFWSpec, err := mdlSelectFirewallModel(assembled, explicitFirewall, defaultModel, cfg)
	if err != nil {
		return nil, err
	}

	reviewer, err := mdlBuildFirewallReviewer(cfg, providers, firewallModel, fwSpec, hasFWSpec, geminiKey, effectiveGeminiBase)
	if err != nil {
		return nil, err
	}

	infos := mdlBuildModelInfos(assembled, defaultModel, firewallModel)
	return &mdlAssembly{
		modelsConfig:  assembled,
		providers:     providers,
		defaultModel:  defaultModel,
		firewallModel: firewallModel,
		modelInfos:    infos,
		reviewer:      reviewer,
	}, nil
}

func mdlResolveEnvLookup(cfg Config) func(string) (string, bool) {
	if cfg.LookupEnv != nil {
		return cfg.LookupEnv
	}
	if cfg.DisableEnv {
		return func(string) (string, bool) { return "", false }
	}
	return os.LookupEnv
}

func mdlResolveConfigValue(explicit, envKey string, lookup func(string) (string, bool)) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		return trimmed
	}
	if lookup == nil || envKey == "" {
		return ""
	}
	val, ok := lookup(envKey)
	if !ok {
		return ""
	}
	return strings.TrimSpace(val)
}

func mdlLoadOptionalModelsFile(explicitPath, dataDir string) (model.ModelsConfig, bool, error) {
	modelsPath := strings.TrimSpace(explicitPath)
	explicit := modelsPath != ""
	if !explicit {
		if strings.TrimSpace(dataDir) == "" {
			return model.ModelsConfig{}, false, nil
		}
		modelsPath = filepath.Join(dataDir, mdlModelsFileName)
	}

	linfo, err := os.Lstat(modelsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !explicit {
			return model.ModelsConfig{}, false, nil
		}
		return model.ModelsConfig{}, false, fmt.Errorf("agent: stat models file %s: %w", modelsPath, err)
	}
	if !explicit && linfo.Mode()&os.ModeSymlink != 0 {
		return model.ModelsConfig{}, false, fmt.Errorf("agent: default models file %s must not be a symlink", modelsPath)
	}
	if linfo.IsDir() {
		return model.ModelsConfig{}, false, fmt.Errorf("agent: models path %s is a directory", modelsPath)
	}
	if linfo.Mode()&os.ModeSymlink == 0 && !linfo.Mode().IsRegular() {
		return model.ModelsConfig{}, false, fmt.Errorf("agent: models path %s is not a regular file", modelsPath)
	}

	//nolint:gosec // modelsPath is server-configured or confined to dataDir/models.json with symlink/regular checks.
	f, err := os.Open(modelsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !explicit {
			return model.ModelsConfig{}, false, nil
		}
		return model.ModelsConfig{}, false, fmt.Errorf("agent: open models file %s: %w", modelsPath, err)
	}
	defer func() { _ = f.Close() }()

	finfo, err := f.Stat()
	if err != nil {
		return model.ModelsConfig{}, false, fmt.Errorf("agent: stat open models file %s: %w", modelsPath, err)
	}
	if !finfo.Mode().IsRegular() {
		return model.ModelsConfig{}, false, fmt.Errorf("agent: models path %s is not a regular file", modelsPath)
	}

	raw, err := io.ReadAll(io.LimitReader(f, mdlMaxModelsFileBytes+1))
	if err != nil {
		return model.ModelsConfig{}, false, fmt.Errorf("agent: read models file %s: %w", modelsPath, err)
	}
	if len(raw) > mdlMaxModelsFileBytes {
		return model.ModelsConfig{}, false, fmt.Errorf("agent: models file %s exceeds %d byte limit", modelsPath, mdlMaxModelsFileBytes)
	}

	cfg, err := mdlParseModelsConfig(raw, modelsPath)
	if err != nil {
		return model.ModelsConfig{}, false, err
	}
	return cfg, true, nil
}

func mdlParseModelsConfig(raw []byte, path string) (model.ModelsConfig, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return model.ModelsConfig{}, fmt.Errorf("agent: parse %s: expected JSON object", path)
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var cfg model.ModelsConfig
	if err := dec.Decode(&cfg); err != nil {
		return model.ModelsConfig{}, fmt.Errorf("agent: parse %s: %w", path, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return model.ModelsConfig{}, fmt.Errorf("agent: parse %s: trailing data after JSON object", path)
	}
	if cfg.Version == 0 {
		cfg.Version = model.CurrentModelsConfigVersion
	}
	if cfg.Favorites == nil {
		cfg.Favorites = []string{}
	}
	if cfg.Providers == nil {
		cfg.Providers = make(map[string]model.ProviderConfig)
	}
	for id, prov := range cfg.Providers {
		if prov.Models == nil {
			prov.Models = []model.ModelConfig{}
			cfg.Providers[id] = prov
		}
	}
	if err := cfg.Validate(); err != nil {
		return model.ModelsConfig{}, fmt.Errorf("agent: validate %s: %w", path, err)
	}
	return cfg, nil
}

func mdlCloneProviderOverrides(src map[string]model.Provider) (map[string]model.Provider, error) {
	dst := make(map[string]model.Provider, len(src)+2)
	for rawKey, prov := range src {
		key := strings.TrimSpace(rawKey)
		if key == "" || key != rawKey || strings.ContainsAny(key, "/ \t\r\n") {
			return nil, fmt.Errorf("agent: invalid provider override key %q", rawKey)
		}
		if mdlIsNilProvider(prov) {
			return nil, fmt.Errorf("agent: provider override %q is nil", key)
		}
		dst[key] = prov
	}
	return dst, nil
}

func mdlFileProviderBaseURL(fileCfg model.ModelsConfig, providerID string) string {
	if fileCfg.Providers == nil {
		return ""
	}
	if prov, ok := fileCfg.Providers[providerID]; ok {
		return strings.TrimSpace(prov.BaseURL)
	}
	return ""
}

func mdlHasProviderFor(providerID string, wireAPI model.WireAPI, providers map[string]model.Provider) bool {
	if providers[providerID] != nil {
		return true
	}
	if wireAPI != "" && providers[string(wireAPI)] != nil {
		return true
	}
	return providers[core.ProviderOverrideWildcard] != nil
}

func mdlResolveProviderFromMap(spec model.ModelSpec, providers map[string]model.Provider) (model.Provider, bool) {
	for _, key := range [3]string{spec.Provider, string(spec.WireAPI), core.ProviderOverrideWildcard} {
		if key != "" {
			if prov := providers[key]; prov != nil {
				return prov, true
			}
		}
	}
	return nil, false
}

func mdlBuiltInGeminiProvider(baseURL string) model.ProviderConfig {
	thinkingMap := mdlGeminiThinkingMap()
	return model.ProviderConfig{
		Name:    "Google Gemini",
		WireAPI: model.WireAPIGoogleGemini,
		BaseURL: baseURL,
		Models: []model.ModelConfig{
			{
				ID:               ModelIDGeminiHelium,
				DisplayName:      "Gemini Helium",
				WireAPI:          model.WireAPIGoogleGemini,
				ContextWindow:    mdlGeminiContextWindow,
				MaxOutput:        mdlGeminiMaxOutput,
				SupportsTools:    mdlBoolPtr(true),
				Inputs:           []string{"text"},
				Reasoning:        mdlBoolPtr(true),
				DefaultThinking:  model.ThinkingLevelMedium,
				ThinkingLevelMap: mdlCloneThinkingMap(thinkingMap),
			},
			{
				ID:               ModelIDGemini4Neon,
				DisplayName:      "Gemini 4 Neon",
				WireAPI:          model.WireAPIGoogleGemini,
				ContextWindow:    mdlGeminiContextWindow,
				MaxOutput:        mdlGeminiMaxOutput,
				SupportsTools:    mdlBoolPtr(true),
				Inputs:           []string{"text"},
				Reasoning:        mdlBoolPtr(true),
				DefaultThinking:  model.ThinkingLevelMedium,
				ThinkingLevelMap: mdlCloneThinkingMap(thinkingMap),
			},
			{
				ID:               ModelIDGemini4Carbon,
				DisplayName:      "Gemini 4 Carbon",
				WireAPI:          model.WireAPIGoogleGemini,
				ContextWindow:    mdlGeminiContextWindow,
				MaxOutput:        mdlGeminiMaxOutput,
				SupportsTools:    mdlBoolPtr(true),
				Inputs:           []string{"text"},
				Reasoning:        mdlBoolPtr(true),
				DefaultThinking:  model.ThinkingLevelMedium,
				ThinkingLevelMap: mdlCloneThinkingMap(thinkingMap),
			},
		},
	}
}

func mdlBuiltInDeepSeekProvider(baseURL string, includeLegacyAliases bool) model.ProviderConfig {
	v4ThinkingMap := mdlDeepSeekV4ThinkingMap()
	models := []model.ModelConfig{
		{
			ID:               ModelIDDeepSeekFlash,
			DisplayName:      "DeepSeek V4.1 Flash",
			WireAPI:          model.WireAPIOpenAICompletions,
			ContextWindow:    mdlDeepSeekV4ContextWindow,
			MaxOutput:        mdlDeepSeekV4MaxOutput,
			SupportsTools:    mdlBoolPtr(true),
			Inputs:           []string{"text"},
			Reasoning:        mdlBoolPtr(true),
			DefaultThinking:  model.ThinkingLevelHigh,
			ThinkingLevelMap: mdlCloneThinkingMap(v4ThinkingMap),
		},
		{
			ID:               ModelIDDeepSeekV4Pro,
			DisplayName:      "DeepSeek V4 Pro",
			WireAPI:          model.WireAPIOpenAICompletions,
			ContextWindow:    mdlDeepSeekV4ContextWindow,
			MaxOutput:        mdlDeepSeekV4MaxOutput,
			SupportsTools:    mdlBoolPtr(true),
			Inputs:           []string{"text"},
			Reasoning:        mdlBoolPtr(true),
			DefaultThinking:  model.ThinkingLevelHigh,
			ThinkingLevelMap: mdlCloneThinkingMap(v4ThinkingMap),
		},
	}
	if includeLegacyAliases {
		legacyCompat := &model.CompatConfig{SupportsReasoningEffort: mdlBoolPtr(false)}
		models = append(models,
			model.ModelConfig{
				ID:            ModelIDDeepSeekChat,
				DisplayName:   "DeepSeek Chat",
				WireAPI:       model.WireAPIOpenAICompletions,
				ContextWindow: mdlDeepSeekLegacyContext,
				MaxOutput:     mdlDeepSeekLegacyChatOutput,
				SupportsTools: mdlBoolPtr(true),
				Inputs:        []string{"text"},
				Reasoning:     mdlBoolPtr(false),
				Compat:        legacyCompat.Clone(),
			},
			model.ModelConfig{
				ID:            ModelIDDeepSeekReasoner,
				DisplayName:   "DeepSeek Reasoner",
				WireAPI:       model.WireAPIOpenAICompletions,
				ContextWindow: mdlDeepSeekLegacyContext,
				MaxOutput:     mdlDeepSeekLegacyReasOutput,
				SupportsTools: mdlBoolPtr(true),
				Inputs:        []string{"text"},
				Reasoning:     mdlBoolPtr(true),
				Compat:        legacyCompat.Clone(),
			},
		)
	}
	return model.ProviderConfig{
		Name:    "DeepSeek",
		WireAPI: model.WireAPIOpenAICompletions,
		BaseURL: baseURL,
		Compat:  mdlDeepSeekCompat(),
		Models:  models,
	}
}

func mdlUsesLegacyDeepSeekAlias(rawRef string) bool {
	ref := strings.TrimSpace(rawRef)
	if ref == "" {
		return false
	}
	if provID, modID, hasSlash := strings.Cut(ref, "/"); hasSlash {
		return provID == ProviderIDDeepSeek && (modID == ModelIDDeepSeekChat || modID == ModelIDDeepSeekReasoner)
	}
	return ref == ModelIDDeepSeekChat || ref == ModelIDDeepSeekReasoner
}

func mdlOverlayFileConfig(
	dst *model.ModelsConfig,
	fileCfg model.ModelsConfig,
	providers map[string]model.Provider,
	explicitGeminiBase, explicitDeepSeekBase string,
) {
	provIDs := make([]string, 0, len(fileCfg.Providers))
	for id := range fileCfg.Providers {
		provIDs = append(provIDs, id)
	}
	slices.Sort(provIDs)

	for _, provID := range provIDs {
		fileProv := fileCfg.Providers[provID].Clone()
		if !mdlHasProviderFor(provID, fileProv.WireAPI, providers) {
			continue
		}
		existing, ok := dst.Providers[provID]
		if !ok {
			dst.Providers[provID] = fileProv
			continue
		}
		if strings.TrimSpace(fileProv.Name) != "" {
			existing.Name = fileProv.Name
		}
		if fileProv.WireAPI != "" {
			existing.WireAPI = fileProv.WireAPI
		}
		if strings.TrimSpace(fileProv.BaseURL) != "" {
			if (provID != ProviderIDGemini || explicitGeminiBase == "") &&
				(provID != ProviderIDDeepSeek || explicitDeepSeekBase == "") {
				existing.BaseURL = fileProv.BaseURL
			}
		}
		if fileProv.Compat != nil {
			existing.Compat = fileProv.Compat.Clone()
		}
		for _, m := range fileProv.Models {
			mdlUpsertModelConfig(&existing, m)
		}
		dst.Providers[provID] = existing
	}

	for _, fav := range fileCfg.Favorites {
		if _, ok := mdlLookupSpec(*dst, fav); ok {
			dst.Favorites = append(dst.Favorites, fav)
		}
	}
}

func mdlOverlayCustomSpecs(
	dst *model.ModelsConfig,
	specs []model.ModelSpec,
	providers map[string]model.Provider,
) error {
	for i, rawSpec := range specs {
		spec := rawSpec.Clone()
		spec.Provider = strings.TrimSpace(spec.Provider)
		spec.Model = strings.TrimSpace(spec.Model)
		if spec.Provider == "" || spec.Model == "" {
			return fmt.Errorf("agent: custom models[%d] requires non-empty provider and model", i)
		}
		if spec.WireAPI == "" {
			spec.WireAPI = model.WireAPIOpenAICompletions
		}
		if !mdlHasProviderFor(spec.Provider, spec.WireAPI, providers) {
			return fmt.Errorf("%w: custom model %s/%s has no configured provider", ErrInvalidModel, spec.Provider, spec.Model)
		}

		prov, ok := dst.Providers[spec.Provider]
		if !ok {
			prov = model.ProviderConfig{
				Name:    spec.Provider,
				WireAPI: spec.WireAPI,
				BaseURL: spec.BaseURL,
				Models:  []model.ModelConfig{},
			}
		} else if prov.BaseURL == "" && spec.BaseURL != "" {
			prov.BaseURL = spec.BaseURL
		}

		mc := model.ModelConfig{
			ID:                spec.Model,
			DisplayName:       spec.DisplayName,
			WireAPI:           spec.WireAPI,
			ContextWindow:     spec.ContextWindow,
			MaxOutput:         spec.MaxOutput,
			SupportsTools:     mdlBoolPtr(spec.SupportsTools),
			Inputs:            slices.Clone(spec.Inputs),
			Reasoning:         mdlBoolPtr(spec.Reasoning),
			DefaultThinking:   spec.DefaultThinking,
			ThinkingLevelMap:  mdlCloneThinkingMap(spec.ThinkingLevelMap),
			ThinkingMapSource: spec.ThinkingMapSource,
			Pricing:           spec.Pricing.Clone(),
			Compat:            spec.Compat.Clone(),
		}
		mdlUpsertModelConfig(&prov, mc)
		dst.Providers[spec.Provider] = prov
	}
	return nil
}

func mdlUpsertModelConfig(prov *model.ProviderConfig, m model.ModelConfig) {
	for i := range prov.Models {
		if prov.Models[i].ID == m.ID {
			prov.Models[i] = m.Clone()
			return
		}
	}
	prov.Models = append(prov.Models, m.Clone())
}

func mdlSelectDefaultModel(
	cfg model.ModelsConfig,
	explicit string,
	customSpecs []model.ModelSpec,
) (string, error) {
	if len(cfg.Providers) == 0 {
		return "", nil
	}
	if explicit != "" {
		spec, ok := mdlLookupSpec(cfg, explicit)
		if !ok {
			return "", fmt.Errorf("%w: default model %q is not registered or unavailable", ErrInvalidModel, explicit)
		}
		return model.FormatModelRef(spec.Provider, spec.Model), nil
	}

	for _, preferred := range []string{DefaultGeminiModelRef, DefaultDeepSeekModelRef} {
		if spec, ok := mdlLookupSpec(cfg, preferred); ok {
			return model.FormatModelRef(spec.Provider, spec.Model), nil
		}
	}
	for _, fav := range cfg.Favorites {
		if spec, ok := mdlLookupSpec(cfg, fav); ok {
			return model.FormatModelRef(spec.Provider, spec.Model), nil
		}
	}
	for _, cs := range customSpecs {
		ref := model.FormatModelRef(strings.TrimSpace(cs.Provider), strings.TrimSpace(cs.Model))
		if spec, ok := mdlLookupSpec(cfg, ref); ok {
			return model.FormatModelRef(spec.Provider, spec.Model), nil
		}
	}
	for _, provID := range mdlOrderedProviderIDs(cfg.Providers) {
		prov := cfg.Providers[provID]
		if len(prov.Models) > 0 {
			return model.FormatModelRef(provID, prov.Models[0].ID), nil
		}
	}
	return "", nil
}

func mdlSelectFirewallModel(
	cfg model.ModelsConfig,
	explicitFirewall, defaultModel string,
	serviceCfg Config,
) (string, model.ModelSpec, bool, error) {
	ref := cmp.Or(explicitFirewall, defaultModel)
	if ref == "" {
		if !mdlIsNilProvider(serviceCfg.FirewallProvider) {
			return mdlFallbackFirewallID, model.ModelSpec{
				Provider: "firewall",
				Model:    "reviewer",
				WireAPI:  model.WireAPIOpenAICompletions,
			}, true, nil
		}
		return "", model.ModelSpec{}, false, nil
	}
	if len(cfg.Providers) == 0 && mdlIsNilProvider(serviceCfg.FirewallProvider) && mdlIsNilReviewer(serviceCfg.FirewallReviewer) {
		return "", model.ModelSpec{}, false, nil
	}

	if spec, ok := mdlLookupSpec(cfg, ref); ok {
		return model.FormatModelRef(spec.Provider, spec.Model), spec, true, nil
	}

	if !mdlIsNilProvider(serviceCfg.FirewallProvider) || !mdlIsNilReviewer(serviceCfg.FirewallReviewer) {
		provID, modID, hasSlash := strings.Cut(ref, "/")
		if !hasSlash {
			provID, modID = "firewall", ref
		}
		return ref, model.ModelSpec{
			Provider: strings.TrimSpace(provID),
			Model:    strings.TrimSpace(modID),
			WireAPI:  model.WireAPIOpenAICompletions,
		}, true, nil
	}

	return "", model.ModelSpec{}, false, fmt.Errorf("%w: firewall model %q is not registered or unavailable", ErrInvalidModel, ref)
}

func mdlBuildFirewallReviewer(
	cfg Config,
	providers map[string]model.Provider,
	firewallRef string,
	fwSpec model.ModelSpec,
	hasFWSpec bool,
	geminiKey string,
	geminiBaseURL string,
) (guard.Reviewer, error) {
	if !mdlIsNilReviewer(cfg.FirewallReviewer) {
		return cfg.FirewallReviewer, nil
	}
	if !mdlIsNilProvider(cfg.FirewallProvider) {
		wrapped := mdlWrapWireObservers(cfg.FirewallProvider, cfg.WireObservers)
		rev, err := guard.NewModelReviewer(wrapped, fwSpec)
		if err != nil {
			return nil, fmt.Errorf("agent: build firewall reviewer: %w", err)
		}
		return rev, nil
	}
	if !hasFWSpec || firewallRef == "" {
		return nil, nil
	}
	prov, ok := mdlResolveProviderFromMap(fwSpec, providers)
	if !ok {
		return nil, fmt.Errorf("%w: firewall model %q has no available provider", ErrInvalidModel, firewallRef)
	}
	wrapped := mdlWrapWireObservers(prov, cfg.WireObservers)
	rev, err := guard.NewModelReviewer(wrapped, fwSpec)
	if err != nil {
		return nil, fmt.Errorf("agent: build firewall reviewer: %w", err)
	}
	if geminiKey != "" && cfg.Providers[ProviderIDGemini] == nil && fwSpec.Provider == ProviderIDGemini {
		hybrid, err := guard.NewDecision2HybridReviewer(guard.Decision2Config{
			APIKey:   geminiKey,
			BaseURL:  geminiBaseURL,
			Fallback: rev,
		})
		if err != nil {
			return nil, fmt.Errorf("agent: build decision2 hybrid firewall reviewer: %w", err)
		}
		return hybrid, nil
	}
	return rev, nil
}

func mdlWrapWireObservers(prov model.Provider, observers []model.WireObserver) model.Provider {
	if mdlIsNilProvider(prov) || len(observers) == 0 {
		return prov
	}
	valid := make([]model.WireObserver, 0, len(observers))
	for _, obs := range observers {
		if obs != nil {
			valid = append(valid, obs)
		}
	}
	if len(valid) == 0 {
		return prov
	}
	return &mdlWireObserverProvider{inner: prov, observers: valid}
}

func mdlBuildModelInfos(cfg model.ModelsConfig, defaultModel, firewallModel string) []ModelInfo {
	infos := make([]ModelInfo, 0)
	for _, provID := range mdlOrderedProviderIDs(cfg.Providers) {
		prov := cfg.Providers[provID]
		for _, m := range prov.Models {
			spec := m.ToSpec(provID, prov)
			ref := model.FormatModelRef(provID, m.ID)
			infos = append(infos, ModelInfo{
				Ref:              ref,
				ProviderID:       provID,
				ModelID:          m.ID,
				DisplayName:      cmp.Or(strings.TrimSpace(spec.DisplayName), m.ID),
				IsDefault:        ref == defaultModel,
				IsFirewall:       ref == firewallModel,
				SupportsThinking: spec.Reasoning,
				SupportsTools:    spec.SupportsTools,
				ContextWindow:    spec.ContextWindow,
				MaxOutput:        spec.MaxOutput,
			})
		}
	}
	return infos
}

func mdlOrderedProviderIDs(providers map[string]model.ProviderConfig) []string {
	ids := make([]string, 0, len(providers))
	for id := range providers {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int {
		ra, rb := mdlProviderRank(a), mdlProviderRank(b)
		if ra != rb {
			return ra - rb
		}
		return strings.Compare(a, b)
	})
	return ids
}

func mdlProviderRank(id string) int {
	switch id {
	case ProviderIDGemini:
		return 0
	case ProviderIDDeepSeek:
		return 1
	default:
		return 2
	}
}

func mdlLookupSpec(cfg model.ModelsConfig, rawRef string) (model.ModelSpec, bool) {
	ref := strings.TrimSpace(rawRef)
	if ref == "" {
		return model.ModelSpec{}, false
	}
	if provID, modID, hasSlash := strings.Cut(ref, "/"); hasSlash {
		prov, ok := cfg.Providers[provID]
		if !ok {
			return model.ModelSpec{}, false
		}
		for _, m := range prov.Models {
			if m.ID == modID {
				return m.ToSpec(provID, prov), true
			}
		}
		return model.ModelSpec{}, false
	}

	var matched model.ModelSpec
	count := 0
	for _, provID := range mdlOrderedProviderIDs(cfg.Providers) {
		prov := cfg.Providers[provID]
		for _, m := range prov.Models {
			if m.ID == ref {
				matched = m.ToSpec(provID, prov)
				count++
			}
		}
	}
	if count == 1 {
		return matched, true
	}
	return model.ModelSpec{}, false
}

func mdlDeepSeekCompat() *model.CompatConfig {
	return &model.CompatConfig{
		SupportsReasoningEffort: mdlBoolPtr(true),
	}
}

func mdlDeepSeekV4ThinkingMap() map[model.ThinkingLevel]*string {
	low := "low"
	high := "high"
	return map[model.ThinkingLevel]*string{
		model.ThinkingLevelLow:    &low,
		model.ThinkingLevelMedium: &high,
		model.ThinkingLevelHigh:   &high,
	}
}

func mdlGeminiThinkingMap() map[model.ThinkingLevel]*string {
	low := "LOW"
	med := "MEDIUM"
	high := "HIGH"
	return map[model.ThinkingLevel]*string{
		model.ThinkingLevelLow:    &low,
		model.ThinkingLevelMedium: &med,
		model.ThinkingLevelHigh:   &high,
	}
}

func mdlCloneThinkingMap(src map[model.ThinkingLevel]*string) map[model.ThinkingLevel]*string {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[model.ThinkingLevel]*string, len(src))
	for k, v := range src {
		if v == nil {
			dst[k] = nil
			continue
		}
		cp := *v
		dst[k] = &cp
	}
	return dst
}

func mdlBoolPtr(v bool) *bool { return &v }

func mdlIsNilProvider(p model.Provider) bool {
	if p == nil {
		return true
	}
	rv := reflect.ValueOf(p)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}

func mdlIsNilReviewer(r guard.Reviewer) bool {
	if r == nil {
		return true
	}
	rv := reflect.ValueOf(r)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}
