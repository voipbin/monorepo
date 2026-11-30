package hookpath

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
)

// Logger returns the access log middleware. It writes the same line as the default gin logger, except that the
// path goes through Redact, so the webhook secret and the query never reach the log.
func Logger() gin.HandlerFunc {
	return gin.LoggerWithConfig(gin.LoggerConfig{
		Formatter: func(p gin.LogFormatterParams) string {
			return fmt.Sprintf("[GIN] %v | %3d | %13v | %15s | %-7s %q\n%s",
				p.TimeStamp.Format("2006/01/02 - 15:04:05"),
				p.StatusCode,
				p.Latency,
				p.ClientIP,
				p.Method,
				Redact(p.Path),
				p.ErrorMessage,
			)
		},
	})
}

// Recovery returns the recovery middleware. It answers 500 on a panic and logs the panic value only.
// The default gin recovery dumps the whole request (the request line and the headers), which is not wanted.
func Recovery() gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, err any) {
		logrus.WithField("path", Redact(c.Request.URL.Path)).Errorf("Recovered from a panic. err: %v", err)
		c.AbortWithStatus(http.StatusInternalServerError)
	})
}
