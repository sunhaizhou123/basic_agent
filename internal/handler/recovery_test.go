package handler

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestSafeRecoveryDoesNotLogRequestCredentialsOrPanicValue(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var logs bytes.Buffer
	router := gin.New()
	router.Use(SafeRecovery(&logs))
	router.GET("/panic/:id", func(*gin.Context) {
		panic("panic-secret-must-not-leak")
	})

	request := httptest.NewRequest(http.MethodGet, "/panic/sensitive-path-value?token=query-secret", nil)
	request.Header.Set("Authorization", "Bearer authorization-secret")
	request.Header.Set("Cookie", "session_id=cookie-secret")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	logged := logs.String()
	for _, secret := range []string{
		"panic-secret-must-not-leak",
		"sensitive-path-value",
		"query-secret",
		"authorization-secret",
		"cookie-secret",
		"session_id",
	} {
		if strings.Contains(logged, secret) {
			t.Fatalf("recovery log exposed %q: %s", secret, logged)
		}
	}
	if !strings.Contains(logged, "method=GET") || !strings.Contains(logged, "route=/panic/:id") {
		t.Fatalf("recovery log lacks safe routing context: %s", logged)
	}
}
