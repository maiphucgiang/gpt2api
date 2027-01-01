package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/maiphucgiang/gpt2api/internal/protocol"
	"github.com/maiphucgiang/gpt2api/internal/provider"
)

const textOnlyTestMessage = "OpenAI image generation stopped by upstream: text_only_completion"

func TestIsTextOnlyCompletionError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"message", &protocol.UpstreamError{Status: 422, Message: textOnlyTestMessage}, true},
		{"wrapped body", &provider.ImageExecutionError{Stage: "poll", Err: &protocol.UpstreamError{Status: 422, Body: textOnlyTestMessage}}, true},
		{"plain error", errors.New(textOnlyTestMessage), true},
		{"other status", &protocol.UpstreamError{Status: 504, Message: textOnlyTestMessage}, false},
		{"other terminal reason", &protocol.UpstreamError{Status: 422, Message: "blocked"}, false},
		{"success", nil, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isTextOnlyCompletionError(test.err); got != test.want {
				t.Fatalf("isTextOnlyCompletionError(%v) = %t, want %t", test.err, got, test.want)
			}
		})
	}
}

func newImagePollTestServer(t *testing.T, poll http.HandlerFunc) (*Server, *imageTaskFixture) {
	t.Helper()
	fixture := newImageTaskFixtureWithPoll(t, poll)
	cfg := adminTestConfig(t.TempDir())
	cfg.OpenAIBaseURL = fixture.server.URL
	cfg.RequestTimeout = 2 * time.Second
	cfg.ChatMaxRetries = 1
	cfg.ChatRetryCodes = map[int]bool{422: true, 504: true}
	server := New(cfg)
	t.Cleanup(func() { _ = server.Close() })
	if _, _, _, err := server.store.AddAccounts(nil, []map[string]any{{"id": "origin", "access_token": "original-at", "source_type": "chatgpt_web"}}); err != nil {
		t.Fatal(err)
	}
	return server, fixture
}

func writeTextOnlyCompletion(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, textOnlyTestMessage, http.StatusUnprocessableEntity)
}

func TestImageFeedbackSkipsTextOnlyCompletion(t *testing.T) {
	const generation = `{"model":"gpt-image-2","prompt":"fixture"}`
	tests := []struct {
		name, path, body string
		poll             http.HandlerFunc
		status, failures int
	}{
		{"generation", "/v1/images/generations", generation, writeTextOnlyCompletion, 422, 0},
		{"image chat", "/v1/chat/completions", `{"model":"gpt-image-2","messages":[{"role":"user","content":"fixture"}]}`, writeTextOnlyCompletion, 422, 0},
		{"poll timeout", "/v1/images/generations", generation, nil, 504, 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server, fixture := newImagePollTestServer(t, test.poll)
			if test.status == http.StatusGatewayTimeout {
				server.openAIImage.RequestTimeout = 100 * time.Millisecond
			}
			response := imageTaskRequest(server, http.MethodPost, test.path, "api-secret", strings.NewReader(test.body))
			if response.Code != test.status || response.Header().Get("X-Image-Submission-Uncertain") != "true" || fixture.submits.Load() != 1 {
				t.Fatalf("status=%d submissions=%d body=%s", response.Code, fixture.submits.Load(), response.Body.String())
			}
			if test.status == 422 && !strings.Contains(response.Body.String(), textOnlyTestMessage) {
				t.Fatalf("lost text-only error: %s", response.Body.String())
			}
			account := flushedAccount(t, server)
			_, cooling, err := server.accountPool.CooldownOnlyRemaining([]string{"basic"}, nil, isOpenAIAccount, time.Now(), 0)
			if err != nil || cooling != (test.failures > 0) {
				t.Fatalf("cooling=%t err=%v", cooling, err)
			}
			if intValue(account["fail"]) != test.failures || intValue(account["success"]) != 0 {
				t.Fatalf("fail=%v success=%v, want %d/0", account["fail"], account["success"], test.failures)
			}
		})
	}
}

func TestImageTaskTextOnlyCompletionCannotResume(t *testing.T) {
	for _, test := range []struct {
		name         string
		timeoutFirst bool
	}{
		{name: "initial poll"},
		{name: "resumed poll", timeoutFirst: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var polls atomic.Int32
			server, fixture := newImagePollTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				if polls.Add(1) == 1 && test.timeoutFirst {
					_, _ = io.WriteString(w, `{"mapping":{}}`)
					return
				}
				writeTextOnlyCompletion(w, r)
			})
			if test.timeoutFirst {
				server.openAIImage.RequestTimeout = 100 * time.Millisecond
			}
			body := `{"client_task_id":"text-only","prompt":"fixture"}`
			response := imageTaskRequest(server, http.MethodPost, "/api/image-tasks/generations", "api-secret", strings.NewReader(body))
			if response.Code != http.StatusAccepted {
				t.Fatalf("submit: %d %s", response.Code, response.Body.String())
			}
			task := waitImageTask(t, server, "api-secret", "text-only")
			const resumePath = "/api/image-tasks/text-only/resume-poll"
			wantFailures := 0
			if test.timeoutFirst {
				if task["can_resume_poll"] != true || task["error_code"] != "image_poll_timeout" {
					t.Fatalf("timeout not resumable: %#v", task)
				}
				response = imageTaskRequest(server, http.MethodPost, resumePath, "api-secret", nil)
				if response.Code != http.StatusAccepted {
					t.Fatalf("resume: %d %s", response.Code, response.Body.String())
				}
				task = waitImageTask(t, server, "api-secret", "text-only")
				wantFailures = 1
			}
			if task["status"] != "error" || task["can_resume_poll"] != false {
				t.Fatalf("expected a terminal failure: %#v", task)
			}
			if intValue(task["status_code"]) != 422 || task["error_code"] != "text_only_completion" || task["error"] != textOnlyTestMessage {
				t.Fatalf("lost original error: %#v", task)
			}
			response = imageTaskRequest(server, http.MethodPost, resumePath, "api-secret", nil)
			if response.Code != http.StatusConflict || fixture.submits.Load() != 1 {
				t.Fatalf("terminal task resumed: status=%d submissions=%d", response.Code, fixture.submits.Load())
			}
			if failures := intValue(flushedAccount(t, server)["fail"]); failures != wantFailures {
				t.Fatalf("failures=%d, want %d", failures, wantFailures)
			}
		})
	}
}

func TestGenerateImageTextOnlyBatch(t *testing.T) {
	for _, test := range []struct {
		name         string
		secondStatus int
	}{
		{"delayed image", http.StatusOK},
		{"both text only", http.StatusUnprocessableEntity},
		{"other error takes priority", http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			secondReady := make(chan struct{})
			server, fixture := newImagePollTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/backend-api/conversation/conversation-1" {
					writeTextOnlyCompletion(w, r)
					time.AfterFunc(30*time.Millisecond, func() { close(secondReady) })
					return
				}
				select {
				case <-secondReady:
				case <-r.Context().Done():
					t.Error("text-only completion canceled the second poll")
					return
				}
				switch test.secondStatus {
				case http.StatusOK:
					writeHTTPAPIGeneratedImageConversation(w, "file_generated")
				case http.StatusUnprocessableEntity:
					writeTextOnlyCompletion(w, r)
				default:
					http.Error(w, "bad request", test.secondStatus)
				}
			})
			if test.secondStatus == http.StatusOK {
				body := `{"model":"gpt-image-2","prompt":"fixture","n":2,"response_format":"b64_json"}`
				response := imageTaskRequest(server, http.MethodPost, "/v1/images/generations", "api-secret", strings.NewReader(body))
				var result struct {
					Data []map[string]string `json:"data"`
				}
				if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil {
					t.Fatalf("generation: %d %s", response.Code, response.Body.String())
				}
				if len(result.Data) != 1 || result.Data[0]["b64_json"] != base64.StdEncoding.EncodeToString(tinyPNG) {
					t.Fatalf("expected one image, got %v", result.Data)
				}
			} else {
				r := httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
				data, err := server.generateOpenAIImageData(r, r.Context(), "fixture", "gpt-image-2", "1024x1024", "auto", nil, "url", "", 2)
				if len(data) != 0 || upstreamStatus(err) != test.secondStatus || isTextOnlyCompletionError(err) != (test.secondStatus == 422) {
					t.Fatalf("unexpected batch result: data=%v err=%#v", data, err)
				}
				var execution *provider.ImageExecutionError
				if !provider.ImageSubmissionUncertain(err) || !errors.As(err, &execution) || execution.Stage != "poll" || execution.Checkpoint.ConversationID == "" {
					t.Fatalf("lost original poll error: %#v", err)
				}
			}
			if fixture.submits.Load() != 2 {
				t.Fatalf("submissions=%d, want 2", fixture.submits.Load())
			}
		})
	}
}
