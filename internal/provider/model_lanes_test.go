package provider

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/maiphucgiang/gpt2api/internal/model"
)

func TestParseModelLanesFixtures(t *testing.T) {
	for _, tc := range []struct {
		file string
		want model.Lanes
	}{
		{
			file: "testdata/models-free.json",
			want: model.Lanes{"auto": "gpt-6", "thinking-mini": "gpt-6-t-mini"},
		},
		{
			file: "testdata/models-plus.json",
			want: model.Lanes{"auto": "gpt-6-2-instant", "thinking": "gpt-6-2-thinking", "thinking-mini": "gpt-6-t-mini"},
		},
		{
			file: "testdata/models-team.json",
			want: model.Lanes{"auto": "gpt-6-2-instant", "thinking": "gpt-6-2-thinking", "thinking-mini": "gpt-6-t-mini", "pro": "gpt-6-pro"},
		},
	} {
		t.Run(tc.file, func(t *testing.T) {
			raw, err := os.ReadFile(tc.file)
			if err != nil {
				t.Fatal(err)
			}
			var value map[string]any
			if err := json.Unmarshal(raw, &value); err != nil {
				t.Fatal(err)
			}
			got := parseModelLanes(value)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseModelLanes(%s) = %#v; want %#v", tc.file, got, tc.want)
			}
		})
	}
}

func TestParseModelLanesSkipsDisabledVersionsAndUnavailablePresets(t *testing.T) {
	value := map[string]any{
		"categories": []any{
			map[string]any{"model_lane": "thinking_mini", "default_model": "mini-later"},
		},
		"versions": []any{
			map[string]any{
				"enabled": false,
				"intelligence_presets": []any{
					map[string]any{"preset_type": "available", "lane": "instant", "model_slug": "disabled-instant"},
				},
				"slugs": []any{"mini-later"},
			},
			map[string]any{
				"enabled": true,
				"intelligence_presets": []any{
					map[string]any{"preset_type": "unavailable", "lane": "thinking", "model_slug": "unavailable-thinking"},
					map[string]any{"preset_type": "available", "lane": "instant", "model_slug": "first-instant"},
					map[string]any{"preset_type": "available", "lane": "instant", "model_slug": "second-instant"},
					map[string]any{"preset_type": "available", "lane": "pro", "model_slug": "first-pro"},
				},
				"slugs": []any{"not-mini", "mini-later"},
			},
			map[string]any{
				"enabled": true,
				"intelligence_presets": []any{
					map[string]any{"preset_type": "available", "lane": "instant", "model_slug": "later-instant"},
					map[string]any{"preset_type": "available", "lane": "pro", "model_slug": "later-pro"},
				},
				"slugs": []any{"mini-later-2"},
			},
		},
	}
	want := model.Lanes{
		"auto":          "first-instant",
		"thinking-mini": "mini-later",
		"pro":           "first-pro",
	}
	if got := parseModelLanes(value); !reflect.DeepEqual(got, want) {
		t.Fatalf("parseModelLanes() = %#v; want %#v", got, want)
	}
}
