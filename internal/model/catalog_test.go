package model

import "testing"

func TestCatalogContainsCoreModels(t *testing.T) {
	expected := []struct {
		id         string
		name       string
		ownedBy    string
		capability Capability
	}{
		{"auto", "Auto", "openai", Chat},
		{"thinking", "Thinking", "openai", Chat},
		{"thinking-mini", "Thinking Mini", "openai", Chat},
		{"pro", "Pro", "openai", Chat},
		{"gpt-image-2", "GPT Image 2", "openai-compatible", Image},
		{"gpt-image-2.5", "GPT Image 2.5", "openai-compatible", Image | ImageEdit},
		{"gpt-image-2.6", "GPT Image 2.6", "openai-compatible", Image | ImageEdit},
	}
	items := Catalog()
	if len(items) != len(expected) {
		t.Fatalf("catalog has %d models; want %d", len(items), len(expected))
	}
	for i, want := range expected {
		got := items[i]
		if got.ID != want.id || got.Name != want.name || got.OwnedBy != want.ownedBy || got.Capability != want.capability || !got.Enabled {
			t.Fatalf("catalog[%d] = %+v; want id=%s name=%s ownedBy=%s capability=%d", i, got, want.id, want.name, want.ownedBy, want.capability)
		}
		if _, ok := Find(items, want.id); !ok {
			t.Fatalf("catalog missing %q", want.id)
		}
	}
}

func TestImageModelChatCompatibilityRoute(t *testing.T) {
	for _, id := range []string{"gpt-image-2", "gpt-image-2.5", "gpt-image-2.6"} {
		t.Run(id, func(t *testing.T) {
			spec, ok := Find(Catalog(), id)
			if !ok || spec.Capability&Image == 0 || spec.Capability&Chat != 0 {
				t.Fatalf("%s must be listed as an image model, outside the normal chat catalog", id)
			}
			route, ok := ResolveChat(id)
			if !ok || !route.OpenAI || !route.Image {
				t.Fatalf("%s must use the OpenAI image chat-completions route: %+v", id, route)
			}
		})
	}
}

func TestChatLanesStayOnOpenAI(t *testing.T) {
	for _, id := range []string{"auto", "thinking", "thinking-mini", "pro"} {
		route, ok := ResolveChat(id)
		if !ok || !route.OpenAI || route.Image {
			t.Fatalf("Web route changed: %s", id)
		}
	}
}

func TestPublicBSGModelsAreNotCataloguedOrRouted(t *testing.T) {
	for _, id := range []string{"bsg/gpt-6-astra", "bsg/gpt-5.6-sol", "bsg/gpt-5.6-luna", "bsg/gpt-5.6-terra"} {
		if _, ok := Find(Catalog(), id); ok {
			t.Fatalf("catalog still lists %s", id)
		}
		if route, ok := ResolveChat(id); ok {
			t.Fatalf("chat still routes %s: %+v", id, route)
		}
	}
}

func TestSearchPreviewSlugIsNotCataloguedOrRouted(t *testing.T) {
	for _, id := range []string{"gpt-4o-search-preview", "gpt-4o-mini-search-preview", "gpt-5-search-api"} {
		if _, ok := Find(Catalog(), id); ok {
			t.Fatalf("catalog still lists %s", id)
		}
		if route, ok := ResolveChat(id); ok {
			t.Fatalf("chat still routes %s: %+v", id, route)
		}
	}
	if _, ok := ResolveChat("auto"); !ok {
		t.Fatal("default search lane auto must stay routable")
	}
}

func TestUnknownImageModelsAreNotRoutedToOpenAI(t *testing.T) {
	for _, id := range []string{"gpt-image-2.50", "gpt-image-2.5-unknown", "gpt-image-2.5-sunburst", "gpt-image-2.5-flare", "gpt-image-2.6-unknown", "gpt-image-3", "unsupported-image"} {
		if IsOpenAIImage(id) {
			t.Errorf("unexpected OpenAI image model: %s", id)
		}
		if route, ok := ResolveChat(id); ok && (route.Image || route.OpenAI) {
			t.Errorf("unexpected OpenAI image chat route for %s: %+v", id, route)
		}
	}
}
