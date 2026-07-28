package handler

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"basic_agent/internal/auth"
	"basic_agent/internal/ctxmgr"
	"basic_agent/internal/memory"
	"basic_agent/internal/store"

	"github.com/cloudwego/eino/schema"
	"github.com/gin-gonic/gin"
)

func TestForeignThreadCannotBeReadUpdatedOrDeletedSQLite(t *testing.T) {
	handler, checkpointStore, db := newThreadSecurityHandler(t)
	const (
		attackerID = "attacker"
		victimID   = "victim"
		threadID   = "attacker_foreign-row"
		secret     = "victim-only conversation"
	)

	err := checkpointStore.Save(context.Background(), victimID, threadID, &memory.Checkpoint{
		Messages: []*schema.Message{schema.UserMessage(secret)},
	})
	if err != nil {
		t.Fatalf("save victim checkpoint: %v", err)
	}
	if _, err := db.Exec(
		"UPDATE threads SET title = ?, pinned = 1 WHERE id = ? AND user_id = ?",
		"victim title",
		threadID,
		victimID,
	); err != nil {
		t.Fatalf("prepare victim thread metadata: %v", err)
	}

	router := newThreadSecurityRouter(handler, &auth.AuthContext{
		UserID: attackerID,
		Role:   auth.RoleVisitor,
	})

	history := serveThreadRequest(t, router, http.MethodGet, "/history/"+threadID, nil)
	if history.Code != http.StatusNotFound {
		t.Fatalf("foreign history status = %d, body=%s", history.Code, history.Body.String())
	}
	if strings.Contains(history.Body.String(), secret) {
		t.Fatal("foreign history response leaked victim content")
	}

	contextInfo := serveThreadRequest(t, router, http.MethodGet, "/context/"+threadID, nil)
	if contextInfo.Code != http.StatusNotFound {
		t.Fatalf("foreign context status = %d, body=%s", contextInfo.Code, contextInfo.Body.String())
	}

	update := serveThreadRequest(t, router, http.MethodPut, "/threads/"+threadID, map[string]any{
		"title":  "attacker title",
		"pinned": false,
	})
	if update.Code != http.StatusNotFound {
		t.Fatalf("foreign update status = %d, body=%s", update.Code, update.Body.String())
	}

	var title string
	var pinned int
	if err := db.QueryRow(
		"SELECT title, pinned FROM threads WHERE id = ? AND user_id = ?",
		threadID,
		victimID,
	).Scan(&title, &pinned); err != nil {
		t.Fatalf("load victim metadata after foreign update: %v", err)
	}
	if title != "victim title" || pinned != 1 {
		t.Fatalf("foreign update changed victim metadata: title=%q pinned=%d", title, pinned)
	}

	deleteResult := serveThreadRequest(t, router, http.MethodDelete, "/threads/"+threadID, nil)
	if deleteResult.Code != http.StatusNotFound {
		t.Fatalf("foreign delete status = %d, body=%s", deleteResult.Code, deleteResult.Body.String())
	}

	var remaining int
	if err := db.QueryRow(
		"SELECT COUNT(*) FROM threads WHERE id = ? AND user_id = ?",
		threadID,
		victimID,
	).Scan(&remaining); err != nil {
		t.Fatalf("count victim thread after foreign delete: %v", err)
	}
	if remaining != 1 {
		t.Fatalf("foreign delete removed victim thread: remaining=%d", remaining)
	}
	victimCheckpoint, err := checkpointStore.Load(context.Background(), victimID, threadID)
	if err != nil {
		t.Fatalf("load victim checkpoint after foreign delete: %v", err)
	}
	if len(victimCheckpoint.Messages) != 1 || victimCheckpoint.Messages[0].Content != secret {
		t.Fatalf("victim checkpoint changed after foreign delete: %#v", victimCheckpoint.Messages)
	}
}

func TestThreadOwnerCanReadUpdateAndDeleteSQLite(t *testing.T) {
	handler, checkpointStore, db := newThreadSecurityHandler(t)
	const (
		ownerID  = "owner"
		threadID = "owner_thread"
		content  = "owner conversation"
	)

	err := checkpointStore.Save(context.Background(), ownerID, threadID, &memory.Checkpoint{
		Messages: []*schema.Message{schema.UserMessage(content)},
	})
	if err != nil {
		t.Fatalf("save owner checkpoint: %v", err)
	}
	router := newThreadSecurityRouter(handler, &auth.AuthContext{
		UserID: ownerID,
		Role:   auth.RoleVisitor,
	})

	history := serveThreadRequest(t, router, http.MethodGet, "/history/"+threadID, nil)
	if history.Code != http.StatusOK || !strings.Contains(history.Body.String(), content) {
		t.Fatalf("owner history status = %d, body=%s", history.Code, history.Body.String())
	}

	contextInfo := serveThreadRequest(t, router, http.MethodGet, "/context/"+threadID, nil)
	if contextInfo.Code != http.StatusOK {
		t.Fatalf("owner context status = %d, body=%s", contextInfo.Code, contextInfo.Body.String())
	}

	update := serveThreadRequest(t, router, http.MethodPut, "/threads/"+threadID, map[string]any{
		"title":  "updated title",
		"pinned": true,
	})
	if update.Code != http.StatusOK {
		t.Fatalf("owner update status = %d, body=%s", update.Code, update.Body.String())
	}
	var title string
	var pinned int
	if err := db.QueryRow(
		"SELECT title, pinned FROM threads WHERE id = ? AND user_id = ?",
		threadID,
		ownerID,
	).Scan(&title, &pinned); err != nil {
		t.Fatalf("load updated owner metadata: %v", err)
	}
	if title != "updated title" || pinned != 1 {
		t.Fatalf("owner update was not persisted: title=%q pinned=%d", title, pinned)
	}

	deleteResult := serveThreadRequest(t, router, http.MethodDelete, "/threads/"+threadID, nil)
	if deleteResult.Code != http.StatusOK {
		t.Fatalf("owner delete status = %d, body=%s", deleteResult.Code, deleteResult.Body.String())
	}
	var remaining int
	if err := db.QueryRow("SELECT COUNT(*) FROM threads WHERE id = ?", threadID).Scan(&remaining); err != nil {
		t.Fatalf("count deleted owner thread: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("owner thread was not deleted: remaining=%d", remaining)
	}
}

func TestListThreadsReturnsOnlyAuthenticatedOwnersRowsSQLite(t *testing.T) {
	handler, checkpointStore, _ := newThreadSecurityHandler(t)
	if err := checkpointStore.Save(context.Background(), "owner", "owner_thread", &memory.Checkpoint{}); err != nil {
		t.Fatalf("save owner thread: %v", err)
	}
	if err := checkpointStore.Save(context.Background(), "other", "other_thread", &memory.Checkpoint{}); err != nil {
		t.Fatalf("save other thread: %v", err)
	}

	router := newThreadSecurityRouter(handler, &auth.AuthContext{
		UserID: "owner",
		Role:   auth.RoleVisitor,
	})
	response := serveThreadRequest(t, router, http.MethodGet, "/threads", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("list threads status = %d, body=%s", response.Code, response.Body.String())
	}

	var threads []threadInfo
	if err := json.Unmarshal(response.Body.Bytes(), &threads); err != nil {
		t.Fatalf("decode thread list: %v", err)
	}
	if len(threads) != 1 || threads[0].ID != "owner_thread" {
		t.Fatalf("thread list crossed owner boundary: %#v", threads)
	}
}

func TestListThreadsReturnsServerErrorOnScanFailureSQLite(t *testing.T) {
	handler, _, db := newThreadSecurityHandler(t)
	_, err := db.Exec(`
		INSERT INTO threads (id, user_id, title, pinned, checkpoint_json, created_at, updated_at)
		VALUES (?, ?, ?, 0, NULL, 1, ?)
	`, "owner_bad-time", "owner", "bad timestamp", "not-an-integer")
	if err != nil {
		t.Fatalf("insert malformed thread row: %v", err)
	}

	router := newThreadSecurityRouter(handler, &auth.AuthContext{
		UserID: "owner",
		Role:   auth.RoleVisitor,
	})
	response := serveThreadRequest(t, router, http.MethodGet, "/threads", nil)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("scan failure status = %d, body=%s", response.Code, response.Body.String())
	}
}

func TestListThreadsReturnsServerErrorOnRowsIterationFailure(t *testing.T) {
	registerThreadRowsErrorDriver.Do(func() {
		sql.Register(threadRowsErrorDriverName, threadRowsErrorDriver{})
	})
	db, err := sql.Open(threadRowsErrorDriverName, "")
	if err != nil {
		t.Fatalf("open rows-error database: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	handler := &ChatHandler{db: db}
	router := newThreadSecurityRouter(handler, &auth.AuthContext{
		UserID: "owner",
		Role:   auth.RoleVisitor,
	})
	response := serveThreadRequest(t, router, http.MethodGet, "/threads", nil)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("rows iteration failure status = %d, body=%s", response.Code, response.Body.String())
	}
}

func TestContextInfoReturnsServerErrorWhenTokenCountingFails(t *testing.T) {
	handler, checkpointStore, _ := newThreadSecurityHandler(t)
	const threadID = "owner_thread"
	if err := checkpointStore.Save(context.Background(), "owner", threadID, &memory.Checkpoint{
		Messages: []*schema.Message{schema.UserMessage("content")},
	}); err != nil {
		t.Fatalf("save owner checkpoint: %v", err)
	}
	handler.tokenCounter = failingThreadTokenCounter{}

	router := newThreadSecurityRouter(handler, &auth.AuthContext{
		UserID: "owner",
		Role:   auth.RoleVisitor,
	})
	response := serveThreadRequest(t, router, http.MethodGet, "/context/"+threadID, nil)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("token count failure status = %d, body=%s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), "forced token counter failure") {
		t.Fatal("context response leaked internal token counter error")
	}
}

func TestThreadReadsReturnServerErrorForCorruptCheckpointSQLite(t *testing.T) {
	handler, checkpointStore, db := newThreadSecurityHandler(t)
	const threadID = "owner_corrupt"
	if err := checkpointStore.Save(context.Background(), "owner", threadID, &memory.Checkpoint{}); err != nil {
		t.Fatalf("save owner checkpoint: %v", err)
	}
	if _, err := db.Exec(
		"UPDATE threads SET checkpoint_json = ? WHERE id = ? AND user_id = ?",
		"{invalid-json",
		threadID,
		"owner",
	); err != nil {
		t.Fatalf("corrupt checkpoint fixture: %v", err)
	}

	router := newThreadSecurityRouter(handler, &auth.AuthContext{
		UserID: "owner",
		Role:   auth.RoleVisitor,
	})
	for _, path := range []string{"/history/" + threadID, "/context/" + threadID} {
		response := serveThreadRequest(t, router, http.MethodGet, path, nil)
		if response.Code != http.StatusInternalServerError {
			t.Fatalf("corrupt checkpoint %s status = %d, body=%s", path, response.Code, response.Body.String())
		}
		if strings.Contains(response.Body.String(), "invalid-json") {
			t.Fatalf("corrupt checkpoint %s leaked storage details", path)
		}
	}
}

func newThreadSecurityHandler(t *testing.T) (*ChatHandler, *memory.SQLiteCheckpointStore, *sql.DB) {
	t.Helper()
	db, err := store.InitDB(filepath.Join(t.TempDir(), "threads.db"))
	if err != nil {
		t.Fatalf("initialize thread test database: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	checkpointStore := memory.NewSQLiteCheckpointStore(db)
	handler := NewChatHandler(
		nil,
		nil,
		checkpointStore,
		nil,
		ctxmgr.NewEstimatingTokenCounter(),
		nil,
		db,
		nil,
		nil,
	)
	return handler, checkpointStore, db
}

func newThreadSecurityRouter(handler *ChatHandler, caller *auth.AuthContext) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("auth_context", caller)
		c.Next()
	})
	router.GET("/history/:threadId", handler.History)
	router.GET("/context/:threadId", handler.ContextInfo)
	router.GET("/threads", handler.ListThreads)
	router.PUT("/threads/:threadId", handler.UpdateThread)
	router.DELETE("/threads/:threadId", handler.DeleteThread)
	return router
}

func serveThreadRequest(
	t *testing.T,
	router http.Handler,
	method string,
	path string,
	body any,
) *httptest.ResponseRecorder {
	t.Helper()
	var requestBody *bytes.Reader
	if body == nil {
		requestBody = bytes.NewReader(nil)
	} else {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("encode request body: %v", err)
		}
		requestBody = bytes.NewReader(encoded)
	}
	request := httptest.NewRequest(method, path, requestBody)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

type failingThreadTokenCounter struct{}

func (failingThreadTokenCounter) CountMessage(*schema.Message) (int, error) {
	return 0, errors.New("forced token counter failure")
}

func (failingThreadTokenCounter) CountMessages([]*schema.Message) (int, error) {
	return 0, errors.New("forced token counter failure")
}

const threadRowsErrorDriverName = "handler-thread-rows-error"

var (
	registerThreadRowsErrorDriver sync.Once
	errThreadRowsIteration        = errors.New("forced rows iteration failure")
)

type threadRowsErrorDriver struct{}

func (threadRowsErrorDriver) Open(string) (driver.Conn, error) {
	return threadRowsErrorConn{}, nil
}

type threadRowsErrorConn struct{}

func (threadRowsErrorConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepare is unsupported")
}

func (threadRowsErrorConn) Close() error {
	return nil
}

func (threadRowsErrorConn) Begin() (driver.Tx, error) {
	return nil, errors.New("transactions are unsupported")
}

func (threadRowsErrorConn) QueryContext(
	context.Context,
	string,
	[]driver.NamedValue,
) (driver.Rows, error) {
	return &threadRowsErrorRows{}, nil
}

type threadRowsErrorRows struct {
	returned bool
}

func (*threadRowsErrorRows) Columns() []string {
	return []string{"id", "title", "pinned", "updated_at"}
}

func (*threadRowsErrorRows) Close() error {
	return nil
}

func (rows *threadRowsErrorRows) Next(values []driver.Value) error {
	if rows.returned {
		return errThreadRowsIteration
	}
	rows.returned = true
	values[0] = "owner_thread"
	values[1] = "title"
	values[2] = int64(0)
	values[3] = int64(1)
	return nil
}
