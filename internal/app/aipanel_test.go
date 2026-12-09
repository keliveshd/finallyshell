package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"finallyshell/internal/ai"
	"finallyshell/locales"
)

// The key field keeps what is typed across frames: the options page is a
// function run on every frame, and a local would be empty again on the
// next one, which is what made the field look like it took no input.
func TestAIKeyFieldTakesInput(t *testing.T) {
	a, p := testApp(t)
	a.settings.AIProvider = string(ai.ProviderOpenAI)
	a.openOptions()
	a.optionsNav.Page = pageAI
	tt := p.show(t, WindowOptions)

	if err := tt.Click(locales.OptionAIKey()); err != nil {
		t.Fatal(err)
	}
	tt.Type("sk-live-123")
	tt.Frame()
	if got := a.aiUI.keyInput; got != "sk-live-123" {
		t.Fatalf("after typing, keyInput is %q", got)
	}
	// Another frame: the text must still be there.
	tt.Frame()
	if got := a.aiUI.keyInput; got != "sk-live-123" {
		t.Fatalf("after a redraw, keyInput is %q", got)
	}

	// The button saves it to the credential store, not to the settings.
	if err := tt.Click(locales.AiSaveKey()); err != nil {
		t.Fatal(err)
	}
	p.until(t, "the key saved", func() bool {
		return p.secrets()[aiSecretKey(ai.ProviderOpenAI)] == "sk-live-123"
	})
	if a.settings.AIProvider != "" && a.settings.AIProvider != string(ai.ProviderOpenAI) {
		t.Fatalf("provider is %q", a.settings.AIProvider)
	}
	if a.aiUI.keyInput != "" {
		t.Errorf("the field still holds %q after saving", a.aiUI.keyInput)
	}
	p.until(t, "the page says a key is kept", func() bool { return a.aiUI.keyKept && tt.HasText(locales.AiKeySaved()) })
}

// The fetch button asks the provider for its models and the page shows
// them as a picker; picking one writes it to the settings.
func TestAIFetchModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-live-123" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"no key"}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"gpt-4o"},{"id":"gpt-4o-mini"},{"id":"gpt-4o"}]}`)
	}))
	defer srv.Close()

	a, p := testApp(t)
	a.settings.AIProvider = string(ai.ProviderCustom)
	a.settings.AIBaseURL = srv.URL + "/v1"

	a.openOptions()
	a.optionsNav.Page = pageAI
	tt := p.show(t, WindowOptions)

	// The key is typed but not saved: fetching uses it as it is, so the
	// list can be seen before deciding to keep the key.
	if err := tt.Click(locales.OptionAIKey()); err != nil {
		t.Fatal(err)
	}
	tt.Type("sk-live-123")
	tt.Frame()
	if err := tt.Click(locales.AiFetchModels()); err != nil {
		t.Fatal(err)
	}
	p.until(t, "the model list", func() bool { return len(a.aiUI.models) > 0 })
	tt.Frame()
	// Sorted and deduplicated: the server listed gpt-4o twice.
	want := []string{"gpt-4o", "gpt-4o-mini"}
	if fmt.Sprint(a.aiUI.models) != fmt.Sprint(want) {
		t.Fatalf("models are %q, want %q", a.aiUI.models, want)
	}
	if a.aiUI.modelsErr != nil {
		t.Fatalf("modelsErr is %v", a.aiUI.modelsErr)
	}
	saveShot(t, tt, "options-ai-models-en.png")

	// The picker is drawn with the list; it opens on a click, and
	// picking writes the setting.
	if err := tt.Click("gpt-4o"); err != nil {
		t.Fatalf("the picker does not show %q: %v", "gpt-4o", err)
	}
	if err := tt.Click("gpt-4o-mini"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := a.settings.AIModel; got != "gpt-4o-mini" {
		t.Fatalf("AIModel is %q", got)
	}
}

// A provider that refuses the key says so under the field instead of
// leaving the page silent.
func TestAIFetchModelsReportsTheError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"bad key"}}`)
	}))
	defer srv.Close()

	a, p := testApp(t)
	a.settings.AIProvider = string(ai.ProviderCustom)
	a.settings.AIBaseURL = srv.URL + "/v1"
	p.put(aiSecretKey(ai.ProviderCustom), "sk-wrong")

	a.openOptions()
	a.optionsNav.Page = pageAI
	tt := p.show(t, WindowOptions)
	if err := tt.Click(locales.AiFetchModels()); err != nil {
		t.Fatal(err)
	}
	p.until(t, "the error", func() bool { return a.aiUI.modelsErr != nil })
	tt.Frame()
	if len(a.aiUI.models) != 0 {
		t.Errorf("models are %q after a refused key", a.aiUI.models)
	}
	if !tt.HasText(a.aiUI.modelsErr.Error()) {
		t.Errorf("the page does not show %q; texts %q", a.aiUI.modelsErr.Error(), tt.Texts())
	}
}
