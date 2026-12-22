package registry_test

import (
	"encoding/json"
	"io/fs"
	"path"
	"strings"
	"testing"

	registry "github.com/veildawn/ai-model-registry"
)

// The embed pattern is `providers/*.json`, which silently matches whatever is
// there — so a provider added to index.json without its file, or a file added
// without listing it, both compile. The consumer only finds out at boot, on the
// offline path, where it has no second source to fall back to.
func TestEmbeddedFilesMatchIndex(t *testing.T) {
	raw, err := registry.Files.ReadFile("index.json")
	if err != nil {
		t.Fatal(err)
	}
	var idx struct {
		Version   int      `json:"version"`
		Providers []string `json:"providers"`
	}
	if err := json.Unmarshal(raw, &idx); err != nil {
		t.Fatal(err)
	}
	if idx.Version != 1 {
		t.Fatalf("index version = %d, want 1", idx.Version)
	}
	if len(idx.Providers) == 0 {
		t.Fatal("index lists no providers")
	}

	listed := make(map[string]bool, len(idx.Providers))
	for _, name := range idx.Providers {
		listed[name] = true
		var prov struct {
			Models []struct {
				Model string `json:"model"`
			} `json:"models"`
		}
		file := path.Join("providers", name+".json")
		body, err := registry.Files.ReadFile(file)
		if err != nil {
			t.Errorf("index lists %q but %s is not embedded: %v", name, file, err)
			continue
		}
		if err := json.Unmarshal(body, &prov); err != nil {
			t.Errorf("%s: %v", file, err)
		}
	}

	embedded, err := fs.Glob(registry.Files, "providers/*.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range embedded {
		name := path.Base(file)
		name = name[:len(name)-len(".json")]
		if !listed[name] {
			t.Errorf("%s is embedded but index.json does not list %q, so no consumer reads it", file, name)
		}
	}
}

// The delegated sync enrolls an id the vendor's namespace grew that this file
// does not have (AUTO_ENROLL in scripts/sync_prices.py), so the file now carries
// litellm rows beside the two official ones — the shape every other first-party
// file already has. What this test protects is narrower: the official pins are
// still present, still manual (the sync never rewrites a manual row), and still
// at DeepSeek's list rates.
func TestDeepSeekOfficialOffPeakPricing(t *testing.T) {
	body, err := registry.Files.ReadFile("providers/deepseek.json")
	if err != nil {
		t.Fatal(err)
	}
	var provider struct {
		Models []struct {
			Model           string  `json:"model"`
			PromptPer1M     float64 `json:"prompt_per_1m"`
			CompletionPer1M float64 `json:"completion_per_1m"`
			CacheReadPer1M  float64 `json:"cache_read_per_1m"`
			CacheWritePer1M float64 `json:"cache_write_per_1m"`
			Source          string  `json:"source"`
			RateVariants    []struct {
				Name         string  `json:"name"`
				Multiplier   float64 `json:"multiplier"`
				WeekdaysOnly bool    `json:"weekdays_only"`
			} `json:"rate_variants"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &provider); err != nil {
		t.Fatal(err)
	}

	type rates struct {
		prompt, completion, cacheRead, cacheWrite float64
	}
	want := map[string]rates{
		// The vendor's DISCOUNT tier is the base card (2026-10-28 list:
		// off-peak applies outside weekdays 01:00-04:00 & 06:00-10:00 UTC);
		// the peak tier rides each row as a x2 rate variant.
		"deepseek-v4-flash": {0.15, 0.60, 0.003, 0},
		"deepseek-v4-pro":   {0.66, 1.98, 0.022, 0},
	}
	for _, model := range provider.Models {
		expected, ok := want[model.Model]
		if !ok {
			continue // a row the sync enrolled; not this test's business
		}
		delete(want, model.Model)
		if model.Source != "manual" {
			t.Errorf("%s source = %q, want manual so the official rates are not overwritten", model.Model, model.Source)
		}
		if got := (rates{model.PromptPer1M, model.CompletionPer1M, model.CacheReadPer1M, model.CacheWritePer1M}); got != expected {
			t.Errorf("%s rates = %#v, want %#v", model.Model, got, expected)
		}
		if len(model.RateVariants) != 1 || model.RateVariants[0].Name != "peak" ||
			model.RateVariants[0].Multiplier != 2 || !model.RateVariants[0].WeekdaysOnly {
			t.Errorf("%s rate variants = %#v, want one weekday peak at x2", model.Model, model.RateVariants)
		}
	}
	for model := range want {
		t.Errorf("missing DeepSeek model %q", model)
	}
}

func TestStepFunOfficialModels(t *testing.T) {
	body, err := registry.Files.ReadFile("providers/stepfun.json")
	if err != nil {
		t.Fatal(err)
	}
	var provider struct {
		Models []struct {
			Model           string   `json:"model"`
			PromptPer1M     float64  `json:"prompt_per_1m"`
			CompletionPer1M float64  `json:"completion_per_1m"`
			CacheReadPer1M  float64  `json:"cache_read_per_1m"`
			CacheWritePer1M float64  `json:"cache_write_per_1m"`
			Source          string   `json:"source"`
			Surface         string   `json:"surface"`
			ContextWindow   int      `json:"context_window"`
			OutputCeiling   int      `json:"output_ceiling"`
			EffortLevels    []string `json:"effort_levels"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &provider); err != nil {
		t.Fatal(err)
	}

	type facts struct {
		prompt, completion, cacheRead, cacheWrite float64
		surface                                   string
	}
	want := map[string]facts{
		"step-5-preview":         {1.034447, 2.955563, 0.051722, 0, "chat"},
		"step-3.7-flash":         {0.199501, 1.197003, 0.0399, 0, "chat"},
		"step-3.5-flash-2603":    {0.103445, 0.310334, 0.020689, 0, "chat"},
		"step-3.5-flash":         {0.103445, 0.310334, 0.020689, 0, "chat"},
		"step-router-v1":         {0, 0, 0, 0, "chat"},
		"stepaudio-2.5-chat":     {1.477782, 3.694454, 0.295556, 0, "chat"},
		"stepaudio-2.5-realtime": {1.477782, 10.344471, 0.295556, 0, "audio"},
		"stepaudio-2.5-tts":      {0, 0, 0, 0, "audio"},
		"stepaudio-2.5-asr":      {0, 0, 0, 0, "audio"},
		"step-image-edit-2":      {0, 0, 0, 0, "image"},
	}
	wantEffort := map[string]string{
		"step-5-preview":         "low,medium,high",
		"step-3.7-flash":         "low,medium,high",
		"step-3.5-flash-2603":    "low,high",
		"step-3.5-flash":         "low,medium,high",
		"stepaudio-2.5-realtime": "none",
		"stepaudio-2.5-tts":      "none",
		"stepaudio-2.5-asr":      "none",
		"step-image-edit-2":      "none",
	}

	for _, model := range provider.Models {
		expected, ok := want[model.Model]
		if !ok {
			t.Errorf("unexpected StepFun model %q", model.Model)
			continue
		}
		delete(want, model.Model)
		if model.Source != "manual" {
			t.Errorf("%s source = %q, want manual so the official rates are not overwritten", model.Model, model.Source)
		}
		got := facts{model.PromptPer1M, model.CompletionPer1M, model.CacheReadPer1M, model.CacheWritePer1M, model.Surface}
		if got != expected {
			t.Errorf("%s facts = %#v, want %#v", model.Model, got, expected)
		}
		if expectedEffort, ok := wantEffort[model.Model]; ok {
			gotEffort := strings.Join(model.EffortLevels, ",")
			if gotEffort != expectedEffort {
				t.Errorf("%s effort_levels = %q, want %q", model.Model, gotEffort, expectedEffort)
			}
		} else if len(model.EffortLevels) != 0 {
			t.Errorf("%s effort_levels = %q, want absent (official docs do not publish a ladder)", model.Model, strings.Join(model.EffortLevels, ","))
		}
	}
	for model := range want {
		t.Errorf("missing StepFun model %q", model)
	}
}

// TestStep5WindowAndCeilingAreDifferentNumbers pins the one Step 5 fact that
// looks like a typo when it is not: Step publishes a 1M-token CONTEXT window
// and a 64k maximum RESPONSE as two separate figures, and the window must never
// be copied into the ceiling.
//
// It was copied, once, and the cost was not a display oddity. A consumer
// folding a request into a dialect with a required output bound (Messages'
// max_tokens) reads output_ceiling to fill it, so step-5-preview asked upstream
// for max_tokens=1000000 on a model whose own ceiling is 64000 — a request the
// upstream refuses, on the flagship id, on every Claude-shaped client.
//
// The spec sheet's "max_tokens defaults to INF" is why this is a ceiling worth
// storing rather than leaving blank: the vendor states 64k as the maximum
// response length, and a blank would make the host fall back to a floor two
// orders of magnitude below what the model will actually return.
func TestStep5WindowAndCeilingAreDifferentNumbers(t *testing.T) {
	for _, file := range []string{"providers/stepfun.json", "providers/opencode-go.json"} {
		body, err := registry.Files.ReadFile(file)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		var provider struct {
			Models []struct {
				Model         string `json:"model"`
				ContextWindow int    `json:"context_window"`
				OutputCeiling int    `json:"output_ceiling"`
			} `json:"models"`
		}
		if err := json.Unmarshal(body, &provider); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for _, model := range provider.Models {
			// Scoped by ID, not by window: opencode-go resells a dozen
			// 1M-context models and every other vendor publishes its own
			// ceiling. The 1M/64k pair is a Step 5 fact and nothing else's.
			if !strings.HasPrefix(model.Model, "step-5") {
				continue
			}
			if model.ContextWindow != 1000000 {
				t.Errorf("%s %s context_window = %d, want 1000000", file, model.Model, model.ContextWindow)
				continue
			}
			if model.OutputCeiling != 64000 {
				t.Errorf("%s %s output_ceiling = %d, want 64000 — the context "+
					"window is 1M and the maximum response is 64k; conflating them "+
					"makes a Messages fold ask for more output than the model allows",
					file, model.Model, model.OutputCeiling)
			}
		}
	}
}

// TestTokenHubV41FlashPinsTheOffPeakChoice covers the spellings of
// DeepSeek-V4.1-Flash TokenHub serves — `deepseek/deepseek-flash` (原厂直供,
// DeepSeek's own supply), `deepseek-v4.1-flash` (platform-hosted) and its dated
// 1214 pin. Tencent bills them on a peak/off-peak table and the rows
// deliberately store the off-peak column, so a change to either number means
// somebody re-decided that flattening rather than refreshed a rate.
func TestTokenHubV41FlashPinsTheOffPeakChoice(t *testing.T) {
	body, err := registry.Files.ReadFile("providers/tokenhub.json")
	if err != nil {
		t.Fatal(err)
	}
	var provider struct {
		Models []struct {
			Model           string   `json:"model"`
			PromptPer1M     float64  `json:"prompt_per_1m"`
			CompletionPer1M float64  `json:"completion_per_1m"`
			CacheReadPer1M  float64  `json:"cache_read_per_1m"`
			CacheWritePer1M float64  `json:"cache_write_per_1m"`
			Source          string   `json:"source"`
			ContextWindow   int      `json:"context_window"`
			OutputCeiling   int      `json:"output_ceiling"`
			InputModalities []string `json:"input_modalities"`
			EffortLevels    []string `json:"effort_levels"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &provider); err != nil {
		t.Fatal(err)
	}

	// 1 / 4 / 0.02 CNY per 1M at the repo's frozen ECB rate of 6.7669.
	const (
		input     = 0.147778
		output    = 0.591113
		cacheRead = 0.002956
	)
	want := map[string]bool{
		"deepseek/deepseek-flash":  false,
		"deepseek-v4.1-flash":      false,
		"deepseek-v4.1-flash-1214": false,
	}
	for _, model := range provider.Models {
		seen, ok := want[model.Model]
		if !ok {
			continue
		}
		if seen {
			t.Errorf("%s is published twice", model.Model)
		}
		want[model.Model] = true

		if model.PromptPer1M != input || model.CompletionPer1M != output ||
			model.CacheReadPer1M != cacheRead || model.CacheWritePer1M != 0 {
			t.Errorf("%s rates = %v/%v/%v/%v, want off-peak %v/%v/%v/0",
				model.Model, model.PromptPer1M, model.CompletionPer1M,
				model.CacheReadPer1M, model.CacheWritePer1M, input, output, cacheRead)
		}
		if model.Source != "manual" {
			t.Errorf("%s source = %q, want manual so the daily sync cannot rewrite it",
				model.Model, model.Source)
		}
		// Tencent publishes 1M context / 384k output, and the model reads images.
		if model.ContextWindow != 1000000 || model.OutputCeiling != 393216 {
			t.Errorf("%s window/ceiling = %d/%d, want 1000000/393216",
				model.Model, model.ContextWindow, model.OutputCeiling)
		}
		if got := strings.Join(model.InputModalities, ","); got != "text,image" {
			t.Errorf("%s input_modalities = %q, want %q", model.Model, got, "text,image")
		}
		if got := strings.Join(model.EffortLevels, ","); got != "low,high,max" {
			t.Errorf("%s effort_levels = %q, want %q", model.Model, got, "low,high,max")
		}
	}
	for model, found := range want {
		if !found {
			t.Errorf("missing TokenHub V4.1 Flash row %q", model)
		}
	}
}

func TestClineDeepSeekAndPassModels(t *testing.T) {
	body, err := registry.Files.ReadFile("providers/cline.json")
	if err != nil {
		t.Fatal(err)
	}
	var provider struct {
		Models []struct {
			Model           string   `json:"model"`
			PromptPer1M     float64  `json:"prompt_per_1m"`
			CompletionPer1M float64  `json:"completion_per_1m"`
			CacheReadPer1M  float64  `json:"cache_read_per_1m"`
			CacheWritePer1M float64  `json:"cache_write_per_1m"`
			Source          string   `json:"source"`
			ContextWindow   int      `json:"context_window"`
			OutputCeiling   int      `json:"output_ceiling"`
			InputModalities []string `json:"input_modalities"`
			EffortLevels    []string `json:"effort_levels"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &provider); err != nil {
		t.Fatal(err)
	}

	type facts struct {
		prompt, completion, cacheRead, cacheWrite float64
		window, ceiling                           int
	}
	want := map[string]facts{
		"cline-pass/deepseek-v4.1-flash":    {0.30, 1.20, 0.006, 0, 1000000, 393216},
		"cline-pass/glm-5.3-flash":          {0.15, 0.50, 0.03, 0, 1048576, 128000},
		"cline-pass/kimi-k3":                {3.0, 15.0, 0.30, 0, 1048576, 1048576},
		"cline-pass/mimo-v2.5-pro":          {1.74, 3.48, 0.0145, 0, 1048576, 128000},
		"deepseek/deepseek-chat":            {0.28, 0.42, 0.028, 0, 131072, 8192},
		"deepseek/deepseek-reasoner":        {0.28, 0.42, 0.028, 0, 131072, 65536},
		"deepseek/deepseek-r1":              {0.55, 2.19, 0.14, 0, 65536, 8192},
		"deepseek/deepseek-v4.1-flash":      {0.30, 1.20, 0.006, 0, 1000000, 393216},
		"deepseek/deepseek-v4.1-flash-1017": {0.15, 0.60, 0.003, 0, 1000000, 393216},
		"deepseek/deepseek-v4-pro":          {0.66, 1.98, 0.022, 0, 1000000, 393216},
	}

	for _, model := range provider.Models {
		expected, ok := want[model.Model]
		if !ok {
			continue
		}
		delete(want, model.Model)
		if model.Source != "manual" {
			t.Errorf("%s source = %q, want manual", model.Model, model.Source)
		}
		got := facts{model.PromptPer1M, model.CompletionPer1M, model.CacheReadPer1M, model.CacheWritePer1M, model.ContextWindow, model.OutputCeiling}
		if got != expected {
			t.Errorf("%s facts = %#v, want %#v", model.Model, got, expected)
		}
	}
	for model := range want {
		t.Errorf("missing Cline model %q", model)
	}
}

func TestGeminiDecision1OfficialPricingAndSurface(t *testing.T) {
	for _, file := range []string{"providers/gemini.json", "providers/vertex.json"} {
		body, err := registry.Files.ReadFile(file)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		var provider struct {
			Models []struct {
				Model           string   `json:"model"`
				PromptPer1M     float64  `json:"prompt_per_1m"`
				CompletionPer1M float64  `json:"completion_per_1m"`
				CacheReadPer1M  float64  `json:"cache_read_per_1m"`
				CacheWritePer1M float64  `json:"cache_write_per_1m"`
				Source          string   `json:"source"`
				Surface         string   `json:"surface"`
				ContextWindow   int      `json:"context_window"`
				InputModalities []string `json:"input_modalities"`
			} `json:"models"`
		}
		if err := json.Unmarshal(body, &provider); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		found := false
		for _, m := range provider.Models {
			if m.Model != "gemini-decision-1" {
				continue
			}
			found = true
			if m.Source != "manual" {
				t.Errorf("%s gemini-decision-1 source = %q, want manual", file, m.Source)
			}
			if m.Surface != "decision" {
				t.Errorf("%s gemini-decision-1 surface = %q, want decision", file, m.Surface)
			}
			if m.PromptPer1M != 0.1 || m.CompletionPer1M != 0 || m.CacheReadPer1M != 0 || m.CacheWritePer1M != 0 {
				t.Errorf("%s gemini-decision-1 rates = %v/%v/%v/%v, want 0.1/0/0/0",
					file, m.PromptPer1M, m.CompletionPer1M, m.CacheReadPer1M, m.CacheWritePer1M)
			}
			if m.ContextWindow != 262144 {
				t.Errorf("%s gemini-decision-1 context_window = %d, want 262144", file, m.ContextWindow)
			}
			if got := strings.Join(m.InputModalities, ","); got != "text,image,video,audio,pdf" {
				t.Errorf("%s gemini-decision-1 input_modalities = %q, want text,image,video,audio,pdf", file, got)
			}
		}
		if !found {
			t.Errorf("%s missing gemini-decision-1", file)
		}
	}
}
