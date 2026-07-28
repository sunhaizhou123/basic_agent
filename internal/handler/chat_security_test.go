package handler

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"basic_agent/internal/auth"

	"github.com/gin-gonic/gin"
)

func TestChatSendRejectsForeignThreadBeforeRunningAgent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	body, _ := json.Marshal(sendRequest{Message: "hello", ThreadID: "2_private"})
	ctx.Request = httptest.NewRequest(http.MethodPost, "/chat/send", bytes.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("auth_context", &auth.AuthContext{UserID: "1", Role: auth.RoleVisitor})

	// Dependencies are deliberately nil: owner validation must stop the request
	// before any session load or model execution is attempted.
	(&ChatHandler{}).Send(ctx)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("foreign thread status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestValidateFilePayloadsRejectsInvalidEncodingAndOversizedSet(t *testing.T) {
	if err := validateFilePayloads([]FilePayload{{
		MIMEType: "application/pdf", Name: "x.pdf", Data: "not-base64!",
	}}); err == nil {
		t.Fatal("invalid base64 attachment should be rejected")
	}

	files := make([]FilePayload, maxAttachmentCount+1)
	for index := range files {
		files[index] = FilePayload{MIMEType: "image/png", Name: "x.png", Data: "AA=="}
	}
	if err := validateFilePayloads(files); err == nil {
		t.Fatal("too many attachments should be rejected")
	}
}

func TestDOCXExtractionRejectsZipBombSizedDocumentXML(t *testing.T) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	document, err := writer.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := document.Write([]byte(strings.Repeat("A", maxExtractedDocumentBytes+1))); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = extractTextFromDOCX(base64.StdEncoding.EncodeToString(archive.Bytes()))
	if err == nil || !strings.Contains(err.Error(), "超过大小限制") {
		t.Fatalf("zip bomb error = %v", err)
	}
}
