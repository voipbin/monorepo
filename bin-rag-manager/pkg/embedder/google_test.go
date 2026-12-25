package embedder

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"google.golang.org/genai"
)

const testEmbedModel = "gemini-embedding-001"

// clearGenaiEnv removes every environment variable the genai client reads, so the tests
// do not depend on the host configuration.
func clearGenaiEnv(t *testing.T) {
	t.Helper()

	for _, k := range []string{
		"GOOGLE_API_KEY",
		"GEMINI_API_KEY",
		"GOOGLE_GENAI_USE_VERTEXAI",
		"GOOGLE_CLOUD_PROJECT",
		"GOOGLE_CLOUD_LOCATION",
		"GOOGLE_CLOUD_REGION",
		"GOOGLE_VERTEX_BASE_URL",
		"GOOGLE_APPLICATION_CREDENTIALS",
	} {
		t.Setenv(k, "")
	}
}

type predictRequestBody struct {
	Instances []struct {
		Content  string `json:"content"`
		TaskType string `json:"task_type"`
	} `json:"instances"`
	Parameters struct {
		OutputDimensionality int `json:"outputDimensionality"`
	} `json:"parameters"`
}

type predictCall struct {
	path      string
	text      string
	taskType  string
	dimension int
}

// vertexServer is a fake Vertex AI prediction endpoint.
type vertexServer struct {
	srv *httptest.Server

	mu    sync.Mutex
	calls []predictCall
}

func newVertexServer(t *testing.T, status int, respond func(text string) string) *vertexServer {
	t.Helper()

	vs := &vertexServer{}
	vs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body predictRequestBody
		if err := json.Unmarshal(raw, &body); err != nil || len(body.Instances) != 1 {
			t.Errorf("unexpected request body. err: %v, instances: %d", err, len(body.Instances))
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		vs.mu.Lock()
		vs.calls = append(vs.calls, predictCall{
			path:      r.URL.Path,
			text:      body.Instances[0].Content,
			taskType:  body.Instances[0].TaskType,
			dimension: body.Parameters.OutputDimensionality,
		})
		vs.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(respond(body.Instances[0].Content)))
	}))
	t.Cleanup(vs.srv.Close)

	return vs
}

func (vs *vertexServer) recorded() []predictCall {
	vs.mu.Lock()
	defer vs.mu.Unlock()

	return append([]predictCall(nil), vs.calls...)
}

func newTestEmbedder(t *testing.T, vs *vertexServer) *googleEmbedder {
	t.Helper()
	clearGenaiEnv(t)

	client, err := genai.NewClient(context.Background(), &genai.ClientConfig{
		Backend:     genai.BackendVertexAI,
		Project:     "test-project",
		Location:    "us-east4",
		HTTPClient:  vs.srv.Client(),
		HTTPOptions: genai.HTTPOptions{BaseURL: vs.srv.URL},
	})
	if err != nil {
		t.Fatalf("could not create the genai client. err: %v", err)
	}

	return &googleEmbedder{client: client, model: testEmbedModel}
}

// vectorResponse returns a response with a vector of the given length, filled with value.
func vectorResponse(length int, value float64) string {
	values := make([]string, length)
	for i := range values {
		values[i] = strconv.FormatFloat(value, 'g', -1, 64)
	}

	return `{"predictions":[{"embeddings":{"values":[` + strings.Join(values, ",") + `]}}]}`
}

// vectorByText returns a vector that depends on the request text, so that a caller which mixes
// up the order of the texts is detected.
func vectorByText(text string) string {
	if text == "alpha" {
		return vectorResponse(Dimension, 0.1)
	}
	return vectorResponse(Dimension, 0.2)
}

func Test_EmbedTexts(t *testing.T) {
	vs := newVertexServer(t, http.StatusOK, vectorByText)
	e := newTestEmbedder(t, vs)

	res, err := e.EmbedTexts(context.Background(), []string{"beta", "alpha"})
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if len(res) != 2 || len(res[0]) != Dimension || res[0][0] != float32(0.2) || res[1][0] != float32(0.1) {
		t.Errorf("Wrong match. vectors must follow the order of the texts")
	}

	calls := vs.recorded()
	if len(calls) != 2 {
		t.Fatalf("Wrong match. expect 2 calls, got: %d", len(calls))
	}
	for i, text := range []string{"beta", "alpha"} {
		c := calls[i]
		expectPath := "/projects/test-project/locations/us-east4/publishers/google/models/" + testEmbedModel + ":predict"
		if !strings.HasSuffix(c.path, expectPath) {
			t.Errorf("Wrong match. expect path suffix: %s, got: %s", expectPath, c.path)
		}
		if c.text != text || c.taskType != "RETRIEVAL_DOCUMENT" || c.dimension != 768 {
			t.Errorf("Wrong match. unexpected call: %+v", c)
		}
	}
}

func Test_EmbedTexts_empty(t *testing.T) {
	vs := newVertexServer(t, http.StatusOK, vectorByText)
	e := newTestEmbedder(t, vs)

	res, err := e.EmbedTexts(context.Background(), []string{})
	if err != nil || res != nil || len(vs.recorded()) != 0 {
		t.Errorf("Wrong match. expect no call, got: %v, %v", res, err)
	}
}

func Test_EmbedText(t *testing.T) {
	vs := newVertexServer(t, http.StatusOK, vectorByText)
	e := newTestEmbedder(t, vs)

	res, err := e.EmbedText(context.Background(), "alpha")
	if err != nil || len(res) != Dimension {
		t.Fatalf("Wrong match. expect a vector, got: %d, %v", len(res), err)
	}

	calls := vs.recorded()
	if len(calls) != 1 || calls[0].taskType != "RETRIEVAL_QUERY" || calls[0].dimension != 768 {
		t.Errorf("Wrong match. unexpected calls: %+v", calls)
	}
	if e.Model() != testEmbedModel {
		t.Errorf("Wrong match. expect: %s, got: %s", testEmbedModel, e.Model())
	}
}

func Test_embed_errors(t *testing.T) {
	apiError := func(code int, status string) func(string) string {
		return func(string) string {
			return `{"error":{"code":` + strconv.Itoa(code) + `,"message":"secret input","status":"` + status + `"}}`
		}
	}
	fixed := func(body string) func(string) string { return func(string) string { return body } }

	tests := []struct {
		name string

		status int
		resp   func(string) string

		expectRateLimited  bool
		expectRetryable    bool
		expectRequestError bool
	}{
		{name: "rate limit", status: 429, resp: apiError(429, "RESOURCE_EXHAUSTED"), expectRateLimited: true, expectRetryable: true},
		{name: "server error", status: 500, resp: apiError(500, "INTERNAL"), expectRetryable: true},
		{name: "unavailable", status: 503, resp: apiError(503, "UNAVAILABLE"), expectRetryable: true},
		{name: "request timeout", status: 408, resp: apiError(408, "DEADLINE_EXCEEDED"), expectRetryable: true},
		{name: "canceled by the provider", status: 499, resp: apiError(499, "CANCELLED"), expectRetryable: true},
		{name: "invalid argument", status: 400, resp: apiError(400, "INVALID_ARGUMENT"), expectRequestError: true},
		{name: "permission denied", status: 403, resp: apiError(403, "PERMISSION_DENIED"), expectRequestError: true},
		{name: "other length", status: 200, resp: fixed(vectorResponse(3072, 0.1)), expectRequestError: true},
		{name: "no vector", status: 200, resp: fixed(`{"predictions":[]}`), expectRequestError: true},
		{name: "zero vector", status: 200, resp: fixed(vectorResponse(Dimension, 0)), expectRequestError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vs := newVertexServer(t, tt.status, tt.resp)
			e := newTestEmbedder(t, vs)

			res, err := e.EmbedTexts(context.Background(), []string{"alpha"})
			if err == nil || res != nil {
				t.Fatalf("Wrong match. expect an error, got: %v", err)
			}
			if got := IsRateLimited(err); got != tt.expectRateLimited {
				t.Errorf("Wrong match. rate limited expect: %v, got: %v", tt.expectRateLimited, got)
			}
			if got := IsRetryable(err); got != tt.expectRetryable {
				t.Errorf("Wrong match. retryable expect: %v, got: %v", tt.expectRetryable, got)
			}
			if got := IsRequestError(err); got != tt.expectRequestError {
				t.Errorf("Wrong match. request error expect: %v, got: %v", tt.expectRequestError, got)
			}
			// the provider message may repeat the input, so no form of the error may show it
			_, errQuery := e.EmbedText(context.Background(), "alpha")
			for _, text := range []string{Describe(err), err.Error(), fmt.Sprintf("%v %+v", err, err), errQuery.Error()} {
				if strings.Contains(text, "secret input") {
					t.Errorf("Wrong match. the api error message must not appear: %s", text)
				}
			}
		})
	}
}

func Test_checkVector(t *testing.T) {
	for _, v := range []float32{float32(math.NaN()), float32(math.Inf(1))} {
		values := make([]float32, Dimension)
		values[0] = 1
		values[1] = v
		if err := checkVector(values); !errors.Is(err, ErrUnusableResponse) {
			t.Errorf("Wrong match. expect unusable response for %v, got: %v", v, err)
		}
	}
}

func Test_classification_of_other_errors(t *testing.T) {
	transport := errors.New("connection refused")
	if !IsRetryable(transport) || IsRequestError(transport) || IsRateLimited(transport) {
		t.Errorf("Wrong match. a transport error is only retryable")
	}
	if IsRetryable(context.Canceled) || IsRetryable(nil) {
		t.Errorf("Wrong match. canceled and nil are not retryable")
	}
	if Describe(nil) != "" || Describe(transport) != transport.Error() {
		t.Errorf("Wrong match. unexpected description")
	}
}

// writeCredentialFile writes a service account key with a freshly generated private key.
func writeCredentialFile(t *testing.T) string {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("could not generate a key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("could not marshal the key: %v", err)
	}
	raw, err := json.Marshal(map[string]string{
		"type":         "service_account",
		"project_id":   "test-project",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email": "test@test-project.iam.gserviceaccount.com",
		"token_uri":    "https://token.invalid/token",
	})
	if err != nil {
		t.Fatalf("could not marshal the credential: %v", err)
	}

	path := filepath.Join(t.TempDir(), "credential.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("could not write the credential: %v", err)
	}

	return path
}

// the client is created without any call, so a credential that does not work does not stop the
// service from starting.
func Test_NewGoogleEmbedder(t *testing.T) {
	clearGenaiEnv(t)
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", writeCredentialFile(t))

	res, err := NewGoogleEmbedder(context.Background(), "test-project", "us-east4", testEmbedModel)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	cfg := res.(*googleEmbedder).client.ClientConfig()
	if cfg.Location != "us-east4" || cfg.HTTPOptions.BaseURL != "https://us-east4-aiplatform.googleapis.com/" {
		t.Errorf("Wrong match. unexpected location: %s, base url: %s", cfg.Location, cfg.HTTPOptions.BaseURL)
	}
	if res.Model() != testEmbedModel {
		t.Errorf("Wrong match. expect: %s, got: %s", testEmbedModel, res.Model())
	}
}

func Test_NewGoogleEmbedder_missingCredentialFile(t *testing.T) {
	clearGenaiEnv(t)
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(t.TempDir(), "absent.json"))

	res, err := NewGoogleEmbedder(context.Background(), "test-project", "us-east4", testEmbedModel)
	if err == nil || res != nil {
		t.Errorf("Wrong match. expect an error, got: %v", err)
	}
}

func Test_NewGoogleEmbedder_missingProject(t *testing.T) {
	clearGenaiEnv(t)

	res, err := NewGoogleEmbedder(context.Background(), "", "", testEmbedModel)
	if err == nil || !strings.HasPrefix(err.Error(), "could not create genai client") {
		t.Fatalf("Wrong match. expect error prefix: could not create genai client, got: %v", err)
	}
	if res != nil {
		t.Errorf("Wrong match. expect nil embedder, got: %v", res)
	}
}
