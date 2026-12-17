package apptest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// Env overrides environment variables. {"TRIAGE_WORKERS": "0"} keeps cases pending.
type Env map[string]string

// GeminiKey is the API key the stub expects.
const GeminiKey = "test-key-that-must-stay-secret"

// GeminiStub stands in for Google's generateContent API, so that tests cover the real
// client. Its responses copy the shape of the example in Google's API reference, and its
// errors that of APIError in the official Go SDK (google.golang.org/genai v1.84.0).
type GeminiStub struct {
	url     string
	replies []GeminiReply

	mu       sync.Mutex
	requests []GeminiRequest
}

// GeminiRequest is what the service asked the model.
type GeminiRequest struct {
	SystemInstruction GeminiContent   `json:"systemInstruction"`
	Contents          []GeminiContent `json:"contents"`
	GenerationConfig  struct {
		MaxOutputTokens    int             `json:"maxOutputTokens"`
		ResponseMIMEType   string          `json:"responseMimeType"`
		ResponseJSONSchema json.RawMessage `json:"responseJsonSchema"`
	} `json:"generationConfig"`
	Tools json.RawMessage `json:"tools"`
}

// GeminiContent is one message, in a request or a response.
type GeminiContent struct {
	Role  string `json:"role"`
	Parts []struct {
		Text string `json:"text"`
	} `json:"parts"`
}

// GeminiReply is how the stub answers one request.
type GeminiReply func(w http.ResponseWriter, r *http.Request)

// StubGemini answers the first request with the first reply and so on. The last reply is
// repeated for every further request.
func StubGemini(t *testing.T, replies ...GeminiReply) *GeminiStub {
	t.Helper()
	s := &GeminiStub{replies: replies}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req GeminiRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("gemini stub: request is not JSON: %v", err)
		}
		if got := r.Method + " " + r.URL.String(); got != "POST /v1/models/gemini-3.5-flash-lite:generateContent" {
			t.Errorf("gemini stub: unexpected request %s", got)
		}
		if r.Header.Get("x-goog-api-key") != GeminiKey {
			t.Error("gemini stub: the API key is missing or wrong")
		}
		s.mu.Lock()
		s.requests = append(s.requests, req)
		reply := s.replies[min(len(s.requests), len(s.replies))-1]
		s.mu.Unlock()
		reply(w, r)
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

// Env configures the service to use the stub, with short delays between attempts.
func (s *GeminiStub) Env(overrides Env) Env {
	env := Env{
		"EXTRACTOR": "gemini", "GEMINI_API_KEY": GeminiKey, "GEMINI_BASE_URL": s.url,
		"TRIAGE_RETRY_DELAY": "10ms",
	}
	for k, v := range overrides {
		env[k] = v
	}
	return env
}

// Requests returns what was asked so far.
func (s *GeminiStub) Requests() []GeminiRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]GeminiRequest(nil), s.requests...)
}

// GeminiSays is a complete response with the given text as the model's answer. It reports
// 800 input, 40 output and 11 thinking tokens.
func GeminiSays(text string) GeminiReply { return GeminiStops("STOP", text) }

// GeminiStops is a response that ended for the given finish reason.
func GeminiStops(finishReason, text string) GeminiReply {
	quoted, err := json.Marshal(text)
	if err != nil {
		panic(err)
	}
	return GeminiBody(http.StatusOK, `{
		"candidates": [{
			"content": {"parts": [{"text": `+string(quoted)+`}], "role": "model"},
			"finishReason": "`+finishReason+`",
			"index": 0
		}],
		"modelVersion": "gemini-3.5-flash-lite",
		"responseId": "7xH5aO2bKoGqz7IPv9fx-AQ",
		"usageMetadata": {
			"candidatesTokenCount": 40,
			"promptTokenCount": 800,
			"promptTokensDetails": [{"modality": "TEXT", "tokenCount": 800}],
			"thoughtsTokenCount": 11,
			"totalTokenCount": 851
		}
	}`)
}

// GeminiWaits gives the reply once release is closed, or gives up with the service.
func GeminiWaits(release <-chan struct{}, reply GeminiReply) GeminiReply {
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
			reply(w, r)
		case <-r.Context().Done():
		}
	}
}

// GeminiBody is a response with an exact body.
func GeminiBody(status int, body string) GeminiReply {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// GeminiHangs never answers. It returns once the service gives up.
func GeminiHangs(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }

// GeminiDisconnects closes the connection without an answer.
func GeminiDisconnects(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
