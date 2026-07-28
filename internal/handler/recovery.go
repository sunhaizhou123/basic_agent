package handler

import (
	"io"
	"log"
	"net/http"
	"runtime"

	"github.com/gin-gonic/gin"
)

// SafeRecovery recovers panics without dumping the HTTP request body. Gin's
// built-in recovery intentionally redacts Authorization, but may include
// Cookie and other credential-bearing headers in its request dump. This
// middleware logs the method, route and stack trace but never logs the
// panic value (which may contain credentials or request data) or request
// headers.
func SafeRecovery(writer io.Writer) gin.HandlerFunc {
	if writer == nil {
		writer = io.Discard
	}
	logger := log.New(writer, "", log.LstdFlags)

	return func(c *gin.Context) {
		defer func() {
			if recovered := recover(); recovered != nil {
				route := c.FullPath()
				if route == "" {
					route = "unmatched"
				}
				// Do not log the panic value: it can contain request data or an
				// upstream error with credentials. The stack trace below is
				// sufficient to locate the crash site.
				logger.Printf("panic recovered method=%s route=%s", c.Request.Method, route)
				buf := make([]byte, 4096)
				n := runtime.Stack(buf, false)
				logger.Printf("panic stack:\n%s", string(buf[:n]))
				c.Abort()
				if !c.Writer.Written() {
					c.JSON(http.StatusInternalServerError, gin.H{"error": "内部服务错误"})
				}
			}
		}()
		c.Next()
	}
}
