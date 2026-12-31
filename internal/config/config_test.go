package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDataDirectoryOwnsAllDefaultPersistentPaths(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GPT2API_DATA_DIR", "persist")
	for _, key := range []string{"GO_CONFIG_PATH", "GO_ACCOUNTS_PATH", "GO_AUTH_KEYS_PATH", "GO_IMAGE_DATA_DIR", "GO_VIDEO_DATA_DIR", "GO_REGISTER_PATH"} {
		t.Setenv(key, "")
	}
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(root, "persist")
	for _, path := range []string{cfg.ConfigPath, cfg.AccountsPath, cfg.AuthKeysPath, cfg.ImageDataDir, cfg.VideoDataDir, cfg.RegisterPath} {
		rel, err := filepath.Rel(base, path)
		if err != nil || rel == ".." || filepath.IsAbs(rel) {
			t.Fatalf("path outside configured data directory: %s", path)
		}
		if len(rel) > 3 && rel[:3] == "../" {
			t.Fatalf("path outside configured data directory: %s", path)
		}
	}
}

func TestEditableReasoningEffortDefaults(t *testing.T) {
	t.Setenv("GO_EDITABLE_REASONING_EFFORT", "")
	cfg, err := Load(t.TempDir())
	if err != nil || cfg.EditableReasoningEffort != "extended" {
		t.Fatalf("defaults: %q %v", cfg.EditableReasoningEffort, err)
	}
	t.Setenv("GO_EDITABLE_REASONING_EFFORT", "low")
	cfg, err = Load(t.TempDir())
	if err != nil || cfg.EditableReasoningEffort != "low" {
		t.Fatalf("override: %q %v", cfg.EditableReasoningEffort, err)
	}
}

func TestAuthEnvironmentAliasesPreserveExistingInstallations(t *testing.T) {
	t.Setenv("GPT2API_AUTH_KEY", "")
	t.Setenv("CHATGPT2API_AUTH_KEY", "legacy-test-key")
	cfg, err := Load(t.TempDir())
	if err != nil || cfg.APIKey != "legacy-test-key" {
		t.Fatal("legacy key not retained")
	}
	t.Setenv("GPT2API_AUTH_KEY", "new-test-key")
	cfg, err = Load(t.TempDir())
	if err != nil || cfg.APIKey != "new-test-key" {
		t.Fatal("new key did not take precedence")
	}
}

func TestLegacyRootConfigCopiedWithoutOverwritingDataConfig(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GO_CONFIG_PATH", "")
	t.Setenv("GPT2API_DATA_DIR", "data")
	original := []byte(`{"admin_key":"original-test-key","unknown_compat_field":true}`)
	if err := os.WriteFile(filepath.Join(root, "config.json"), original, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	copied, err := os.ReadFile(cfg.ConfigPath)
	if err != nil || string(copied) != string(original) {
		t.Fatal("legacy config not preserved")
	}
	saved := []byte(`{"admin_key":"saved-test-key"}`)
	if err := os.WriteFile(cfg.ConfigPath, saved, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err != nil {
		t.Fatal(err)
	}
	copied, _ = os.ReadFile(cfg.ConfigPath)
	if string(copied) != string(saved) {
		t.Fatal("existing data config overwritten")
	}
}

func TestRuntimeFieldsPreferConfigJSONWhenEnvUnset(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "VERSION"), []byte("1.3.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"GPT2API_AUTH_KEY", "CHATGPT2API_AUTH_KEY", "GPT2API_ADMIN_KEY", "CHATGPT2API_ADMIN_KEY",
		"GPT2API_WEBUI_KEY", "CHATGPT2API_WEBUI_KEY", "GO_PUBLIC_BASE_URL", "CHATGPT2API_BASE_URL",
		"GO_REQUEST_TIMEOUT_SECONDS", "GO_CHAT_MAX_RETRIES", "GO_IMAGE_ACCOUNT_CONCURRENCY",
		"GO_IMAGE_MAX_CONCURRENCY", "GO_IMAGE_RETENTION_DAYS", "GO_IMAGE_TASK_WORKERS",
		"GO_IMAGE_TASK_QUEUE_SIZE", "GO_IMAGE_TASK_RETENTION_HOURS",
		"GO_EDITABLE_REASONING_EFFORT", "GO_CLEARANCE_ENABLED", "GO_FLARESOLVERR_URL",
		"GO_UPSTREAM_URL", "GO_UPSTREAM_API_KEY", "GO_CONFIG_PATH", "GPT2API_DATA_DIR",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("GO_VERSION", "9.9.9")
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{
		"auth-key": "json-api-key",
		"admin_key": "json-admin-key",
		"webui_key": "json-webui-key",
		"public_base_url": "https://files.example.test",
		"request_timeout_seconds": 90,
		"chat_max_retries": 1,
		"image_account_concurrency": 3,
		"image_max_concurrency": 16,
		"image_retention_days": 7,
		"image_task_workers": 4,
		"image_task_queue_size": 8,
		"image_task_retention_hours": 12,
		"editable_model": "gpt-5-5",
		"editable_reasoning_effort": "low",
		"flaresolverr_url": "http://flaresolverr.example.test:8191",
		"clearance_enabled": true,
		"upstream_url": "http://upstream.example.test",
		"GPT2API_PORT": "9999",
		"GPT2API_IMAGE": "should-not-apply"
	}`)
	if err := os.WriteFile(filepath.Join(dataDir, "config.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIKey != "json-api-key" || cfg.AdminKey != "json-admin-key" || cfg.WebUIKey != "json-webui-key" {
		t.Fatalf("keys: %+v", cfg)
	}
	if cfg.PublicBaseURL != "https://files.example.test" || os.Getenv("GO_PUBLIC_BASE_URL") != "https://files.example.test" {
		t.Fatalf("public base: %q env=%q", cfg.PublicBaseURL, os.Getenv("GO_PUBLIC_BASE_URL"))
	}
	if cfg.RequestTimeout != 90*time.Second || cfg.ChatMaxRetries != 1 || cfg.ImageAccountLimit != 3 || cfg.ImageMaxConcurrency != 16 {
		t.Fatalf("timeouts/concurrency: %+v", cfg)
	}
	if cfg.ImageRetentionDays != 7 || cfg.ImageTaskWorkers != 4 || cfg.ImageTaskQueueSize != 8 || cfg.ImageTaskRetention != 12*time.Hour {
		t.Fatalf("image tasks: %+v", cfg)
	}
	if cfg.EditableReasoningEffort != "low" {
		t.Fatalf("editable reasoning effort: %q", cfg.EditableReasoningEffort)
	}
	if !cfg.ClearanceEnabled || cfg.FlareSolverrURL != "http://flaresolverr.example.test:8191" || cfg.UpstreamURL != "http://upstream.example.test" {
		t.Fatalf("clearance/upstream: %+v", cfg)
	}
	if cfg.ListenAddr != ":8080" || cfg.Version != "1.3.1" {
		t.Fatalf("compose-only JSON keys leaked: listen=%q version=%q", cfg.ListenAddr, cfg.Version)
	}
}

func TestRuntimeEnvOverridesConfigJSON(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GO_CONFIG_PATH", "")
	t.Setenv("GPT2API_DATA_DIR", "data")
	t.Setenv("GO_REQUEST_TIMEOUT_SECONDS", "120")
	t.Setenv("GO_PUBLIC_BASE_URL", "https://env.example.test")
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"editable_model":"json-model","request_timeout_seconds":90,"public_base_url":"https://json.example.test"}`)
	if err := os.WriteFile(filepath.Join(dataDir, "config.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RequestTimeout != 120*time.Second || cfg.PublicBaseURL != "https://env.example.test" {
		t.Fatalf("env did not override: timeout=%v base=%q", cfg.RequestTimeout, cfg.PublicBaseURL)
	}
}

func loadConfigForCompatibility(t *testing.T, raw, publicBaseEnv, requestTimeoutEnv string) Config {
	t.Helper()
	root := t.TempDir()
	t.Setenv("GO_CONFIG_PATH", "")
	t.Setenv("GPT2API_DATA_DIR", "data")
	t.Setenv("GO_PUBLIC_BASE_URL", publicBaseEnv)
	t.Setenv("GO_REQUEST_TIMEOUT_SECONDS", requestTimeoutEnv)
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestFileConfigCompatibilityAliases(t *testing.T) {
	t.Run("base_url fallback synchronizes environment", func(t *testing.T) {
		cfg := loadConfigForCompatibility(t, `{"base_url":"https://compat.example.test"}`, "", "")
		if cfg.PublicBaseURL != "https://compat.example.test" || os.Getenv("GO_PUBLIC_BASE_URL") != "https://compat.example.test" {
			t.Fatalf("base_url was not applied: cfg=%q env=%q", cfg.PublicBaseURL, os.Getenv("GO_PUBLIC_BASE_URL"))
		}
	})

	t.Run("public_base_url takes precedence", func(t *testing.T) {
		cfg := loadConfigForCompatibility(t, `{"public_base_url":"https://canonical.example.test","base_url":"https://compat.example.test"}`, "", "")
		if cfg.PublicBaseURL != "https://canonical.example.test" {
			t.Fatalf("canonical public base was not preferred: %q", cfg.PublicBaseURL)
		}
	})

	t.Run("environment public base takes precedence", func(t *testing.T) {
		cfg := loadConfigForCompatibility(t, `{"base_url":"https://compat.example.test"}`, "https://env.example.test", "")
		if cfg.PublicBaseURL != "https://env.example.test" || os.Getenv("GO_PUBLIC_BASE_URL") != "https://env.example.test" {
			t.Fatalf("environment public base was overwritten: cfg=%q env=%q", cfg.PublicBaseURL, os.Getenv("GO_PUBLIC_BASE_URL"))
		}
	})

	t.Run("image poll timeout is a fallback", func(t *testing.T) {
		cfg := loadConfigForCompatibility(t, `{"image_poll_timeout_secs":240}`, "", "")
		if cfg.RequestTimeout != 240*time.Second {
			t.Fatalf("image poll timeout was not applied: %v", cfg.RequestTimeout)
		}
	})

	t.Run("request timeout takes precedence", func(t *testing.T) {
		cfg := loadConfigForCompatibility(t, `{"request_timeout_seconds":90,"image_poll_timeout_secs":240}`, "", "")
		if cfg.RequestTimeout != 90*time.Second {
			t.Fatalf("canonical request timeout was not preferred: %v", cfg.RequestTimeout)
		}
	})

	for _, test := range []struct {
		name string
		raw  string
		want time.Duration
	}{
		{name: "upper clamp", raw: `{"image_poll_timeout_secs":301}`, want: 300 * time.Second},
		{name: "lower clamp", raw: `{"image_poll_timeout_secs":9}`, want: 10 * time.Second},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := loadConfigForCompatibility(t, test.raw, "", "")
			if cfg.RequestTimeout != test.want {
				t.Fatalf("request timeout = %v, want %v", cfg.RequestTimeout, test.want)
			}
		})
	}

	t.Run("environment request timeout takes precedence", func(t *testing.T) {
		cfg := loadConfigForCompatibility(t, `{"image_poll_timeout_secs":240}`, "", "120")
		if cfg.RequestTimeout != 120*time.Second {
			t.Fatalf("environment request timeout was overwritten: %v", cfg.RequestTimeout)
		}
	})
}
