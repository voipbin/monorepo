package logmask

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func Test_Middlewares_recoveryDumpMasksPoppySession(t *testing.T) {
	prev := gin.Mode()
	defer gin.SetMode(prev)

	for _, mode := range []string{gin.DebugMode, gin.ReleaseMode} {
		t.Run(mode, func(t *testing.T) {
			gin.SetMode(mode)

			out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
			r := gin.New()
			r.Use(Middlewares(nil, out, errOut)...)
			r.GET("/panic", func(*gin.Context) { panic("boom") })

			req := httptest.NewRequest(http.MethodGet, "/panic", nil)
			req.Header.Set("Poppy-Session", "session-value-1234")
			req.Header.Set("poppy-session", "session-value-1234")
			req.Header.Set("Authorization", "Bearer token-value-5678")
			r.ServeHTTP(httptest.NewRecorder(), req)

			log := out.String() + errOut.String()
			for _, secret := range []string{"session-value-1234", "token-value-5678"} {
				if strings.Contains(log, secret) {
					t.Errorf("Wrong match. %s is in the log: %s", secret, log)
				}
			}
		})
	}
}

func Test_Mask_poppySignIn(t *testing.T) {
	in := "GET /poppies/shop/device?user_code=KTRM-WBHZ&state=st-1\nCookie: __Host-poppy_browser=abc"
	expect := "GET /poppies/shop/device?user_code=***&state=***\nCookie: __Host-poppy_browser=***"

	if res := Mask(in); res != expect {
		t.Errorf("Wrong match. expect: %q, got: %q", expect, res)
	}
}
