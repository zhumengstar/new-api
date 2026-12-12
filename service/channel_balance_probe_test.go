package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
)

func TestPickCheapestProbeModel(t *testing.T) {
	ch := &model.Channel{
		Models: "gemini-4-argon,gemini-3.8-flash,gemini-3.1-flash-lite",
	}
	if got := pickCheapestProbeModel(ch); got != "gemini-3.1-flash-lite" {
		t.Fatalf("expected gemini-3.1-flash-lite, got %q", got)
	}

	ch2 := &model.Channel{
		Models: "gemini-nano-banana-3,gemini-4-argon,gemini-3.8-flash",
	}
	if got := pickCheapestProbeModel(ch2); got != "gemini-3.8-flash" {
		t.Fatalf("expected gemini-3.8-flash, got %q", got)
	}
}

func TestMapProbeModelName(t *testing.T) {
	mapping := `{"gemini-3.8-flash":"[官逆]gemini-3.8-flash"}`
	if got := mapProbeModelName(mapping, "gemini-3.8-flash"); got != "[官逆]gemini-3.8-flash" {
		t.Fatalf("unexpected mapped model: %q", got)
	}
	if got := mapProbeModelName(mapping, "gemini-4-argon"); got != "gemini-4-argon" {
		t.Fatalf("expected fallback original model, got %q", got)
	}
}

func TestSendMinimalBalanceProbe(t *testing.T) {
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1beta/models/gemini-3.8-flash:generateContent" {
			t.Errorf("unexpected gemini path: %s", r.URL.Path)
		}
		if r.Header.Get("x-goog-api-key") != "test-key" {
			t.Errorf("missing x-goog-api-key header")
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"hi"}]}}]}`))
	}))
	defer okSrv.Close()

	ok, detail := sendMinimalBalanceProbe(context.Background(), constant.ChannelTypeGemini, okSrv.URL, "test-key", "gemini-3.8-flash")
	if !ok {
		t.Fatalf("expected ok=true, got false (%s)", detail)
	}

	noBalSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":{"message":"insufficient balance"}}`))
	}))
	defer noBalSrv.Close()

	ok, detail = sendMinimalBalanceProbe(context.Background(), constant.ChannelTypeOpenAI, noBalSrv.URL, "test-key", "gpt-4o-mini")
	if ok || !isBalanceExhaustedProbeText(detail) {
		t.Fatalf("expected no-balance failure, got ok=%v detail=%s", ok, detail)
	}
}
