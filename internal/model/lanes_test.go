package model

import "testing"

func TestResolveUpstreamModel(t *testing.T) {
	lanes := Lanes{
		"auto":          "gpt-6-2-instant",
		"thinking":      "gpt-6-2-thinking",
		"thinking-mini": "gpt-6-t-mini",
		"pro":           "gpt-6-pro",
	}
	for id, want := range lanes {
		got, ok := ResolveUpstreamModel(lanes, id)
		if !ok || got != want {
			t.Fatalf("ResolveUpstreamModel(%q) = %q, %v; want %q, true", id, got, ok, want)
		}
	}
	if got, ok := ResolveUpstreamModel(Lanes{"auto": "gpt-6"}, "pro"); ok || got != "" {
		t.Fatalf("missing lane resolved to %q, %v", got, ok)
	}
	if got, ok := ResolveUpstreamModel(nil, "auto"); ok || got != "" {
		t.Fatalf("nil lanes resolved to %q, %v", got, ok)
	}
}

func TestLanesFromFieldsReadsSupportedTableTypes(t *testing.T) {
	want := Lanes{"auto": "gpt-6-2-instant", "thinking": "gpt-6-2-thinking"}
	for _, tc := range []struct {
		name   string
		fields map[string]any
	}{
		{"map string", map[string]any{"model_lanes": map[string]string{"auto": "gpt-6-2-instant", "thinking": "gpt-6-2-thinking"}}},
		{"map any", map[string]any{"model_lanes": map[string]any{"auto": "gpt-6-2-instant", "thinking": "gpt-6-2-thinking"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := LanesFromFields(tc.fields); len(got) != len(want) || got["auto"] != want["auto"] || got["thinking"] != want["thinking"] {
				t.Fatalf("LanesFromFields() = %#v; want %#v", got, want)
			}
			if got, ok := UpstreamModelForAccount(tc.fields, "thinking"); !ok || got != "gpt-6-2-thinking" {
				t.Fatalf("thinking resolved to %q, %v", got, ok)
			}
			if got, ok := UpstreamModelForAccount(tc.fields, "auto"); !ok || got != "gpt-6-2-instant" {
				t.Fatalf("auto resolved to %q, %v", got, ok)
			}
			if got, ok := UpstreamModelForAccount(tc.fields, "pro"); ok || got != "" {
				t.Fatalf("missing pro resolved to %q, %v", got, ok)
			}
		})
	}
}

func TestUpstreamModelForAccountWithoutLanesFallsBackToAuto(t *testing.T) {
	for _, fields := range []map[string]any{
		nil,
		{},
		{"model_lanes": map[string]any{}},
		{"model_lanes": map[string]string{}},
	} {
		if got, ok := UpstreamModelForAccount(fields, "auto"); !ok || got != "auto" {
			t.Fatalf("UpstreamModelForAccount(%#v, auto) = %q, %v", fields, got, ok)
		}
		if got, ok := UpstreamModelForAccount(fields, "thinking"); ok || got != "" {
			t.Fatalf("UpstreamModelForAccount(%#v, thinking) = %q, %v", fields, got, ok)
		}
	}
}
