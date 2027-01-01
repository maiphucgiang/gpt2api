package httpapi

import (
	"net/http"
	"testing"

	"github.com/maiphucgiang/gpt2api/internal/protocol"
	"github.com/maiphucgiang/gpt2api/internal/provider"
)

func TestUpstreamStatusUnwrapsImagePoll422(t *testing.T) {
	err := &provider.ImageExecutionError{
		Stage: "poll",
		Err: &protocol.UpstreamError{
			Status:  http.StatusUnprocessableEntity,
			Message: "OpenAI image generation stopped by upstream: text_only_completion",
		},
	}
	if status := upstreamStatus(err); status != http.StatusUnprocessableEntity {
		t.Fatalf("expected image poll status 422, got %d", status)
	}
}
