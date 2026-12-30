package agent

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLLMRequestsUseGhoulUserAgent(t *testing.T) {
	t.Parallel()
	if LLMUserAgent != "Go-http-client/6.9" {
		t.Fatalf("LLMUserAgent = %q, want Go-http-client/6.9", LLMUserAgent)
	}
	got := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.UserAgent()
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()

	client, err := quotaAwareHTTPClient("", "")
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	if ua := <-got; ua != LLMUserAgent {
		t.Fatalf("User-Agent = %q, want %q", ua, LLMUserAgent)
	}
}

func TestLLMRequestExplicitUserAgentPreserved(t *testing.T) {
	t.Parallel()
	got := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.UserAgent()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client, err := quotaAwareHTTPClient("", "")
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("User-Agent", "Custom-Client/1.0")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	if ua := <-got; ua != "Custom-Client/1.0" {
		t.Fatalf("User-Agent = %q, want explicit header preserved", ua)
	}
}
