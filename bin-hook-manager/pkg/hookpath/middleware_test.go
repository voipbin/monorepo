package hookpath

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
)

const sentinelSecret = "SENTINELsecret0123456789"

// captureOutputs redirects the gin default writer (the access log) and the logrus output into one buffer.
func captureOutputs(t *testing.T) *bytes.Buffer {
	t.Helper()

	var buf bytes.Buffer
	prevGin := gin.DefaultWriter
	prevErr := gin.DefaultErrorWriter
	prevLogrus := logrus.StandardLogger().Out
	gin.DefaultWriter = io.MultiWriter(&buf)
	gin.DefaultErrorWriter = io.MultiWriter(&buf)
	logrus.SetOutput(&buf)
	t.Cleanup(func() {
		gin.DefaultWriter = prevGin
		gin.DefaultErrorWriter = prevErr
		logrus.SetOutput(prevLogrus)
	})

	return &buf
}

func Test_Logger_redactsPathAndQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	buf := captureOutputs(t)

	r := gin.New()
	r.Use(Logger(), Recovery())
	r.Any("/v1.0/conversation/*any", func(c *gin.Context) { c.Status(http.StatusOK) })

	for _, target := range []string{
		"/v1.0/conversation/accounts/abc/" + sentinelSecret + "/cstalk/message",
		"/v1.0/conversation/accounts/abc/" + sentinelSecret + "/cstalk/message?hub.verify_token=" + sentinelSecret,
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, target, strings.NewReader("{}"))
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("Wrong status. got: %d", w.Code)
		}
	}

	out := buf.String()
	if out == "" {
		t.Fatalf("The access log is empty, so the check would be vacuous.")
	}
	if strings.Contains(out, sentinelSecret) {
		t.Errorf("The access log carries the secret: %s", out)
	}
	if !strings.Contains(out, "/v1.0/conversation/accounts/abc") {
		t.Errorf("The access log must keep the path up to the account id: %s", out)
	}
}

func Test_Recovery_noRequestDump(t *testing.T) {
	gin.SetMode(gin.TestMode)
	buf := captureOutputs(t)

	r := gin.New()
	r.Use(Logger(), Recovery())
	r.Any("/v1.0/conversation/*any", func(c *gin.Context) { panic("boom") })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1.0/conversation/accounts/abc/"+sentinelSecret+"/cstalk/message", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+sentinelSecret)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusInternalServerError {
		t.Errorf("Wrong status. expect: 500, got: %d", w.Code)
	}
	out := buf.String()
	if !strings.Contains(out, "Recovered from a panic") {
		t.Errorf("The panic must be logged: %s", out)
	}
	if strings.Contains(out, sentinelSecret) {
		t.Errorf("The log carries the secret or a header: %s", out)
	}
}
