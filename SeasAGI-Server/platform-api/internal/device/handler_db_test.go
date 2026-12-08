package device

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

func initDeviceTestDB(t *testing.T) {
	t.Helper()
	database.Close()
	if err := database.Init(filepath.Join(t.TempDir(), "device-db-test.db")); err != nil {
		t.Fatalf("database init failed: %v", err)
	}
	t.Cleanup(database.Close)
}

func newDeviceRouter(userID string, register func(*gin.RouterGroup)) *gin.Engine {
	router := gin.New()
	group := router.Group("/devices", func(c *gin.Context) {
		c.Set("user_id", userID)
		c.Next()
	})
	register(group)
	return router
}

func serveDevice(router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, req)
	return recorder
}

// Deleting a device bound to the caller should succeed and remove the record.
func TestRemoveDevice(t *testing.T) {
	initDeviceTestDB(t)

	deviceID, err := createDeviceBinding("user-del", "MacBook", "macos")
	if err != nil {
		t.Fatalf("createDeviceBinding failed: %v", err)
	}

	router := newDeviceRouter("user-del", func(g *gin.RouterGroup) {
		g.DELETE("/:id", RemoveDevice)
	})
	recorder := serveDevice(router, http.MethodDelete, "/devices/"+deviceID, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var count int
	if err := database.DB.QueryRow(`SELECT COUNT(*) FROM devices WHERE device_id = ?`, deviceID).Scan(&count); err != nil {
		t.Fatalf("query count failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("device not deleted, count = %d", count)
	}
}

// Deleting a non-existent device returns 404.
func TestRemoveDeviceNotFound(t *testing.T) {
	initDeviceTestDB(t)

	router := newDeviceRouter("user-del", func(g *gin.RouterGroup) {
		g.DELETE("/:id", RemoveDevice)
	})
	recorder := serveDevice(router, http.MethodDelete, "/devices/dev_missing", "")
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", recorder.Code, recorder.Body.String())
	}
}

// The handler writes no response body when the database delete fails.
func TestRemoveDeviceDatabaseError(t *testing.T) {
	initDeviceTestDB(t)
	if _, err := database.DB.Exec(`DROP TABLE devices`); err != nil {
		t.Fatalf("drop devices failed: %v", err)
	}

	router := newDeviceRouter("user-del", func(g *gin.RouterGroup) {
		g.DELETE("/:id", RemoveDevice)
	})
	recorder := serveDevice(router, http.MethodDelete, "/devices/dev_any", "")
	if recorder.Body.Len() != 0 {
		t.Fatalf("expected empty body on database error, got %q", recorder.Body.String())
	}
}

// An invalid binding request body and a database error return 400/500 respectively.
func TestBindDeviceErrorPaths(t *testing.T) {
	initDeviceTestDB(t)

	router := newDeviceRouter("user-bind", func(g *gin.RouterGroup) {
		g.POST("/bind", BindDevice)
	})

	recorder := serveDevice(router, http.MethodPost, "/devices/bind", `{"device_name":`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid body status = %d, want 400: %s", recorder.Code, recorder.Body.String())
	}

	if _, err := database.DB.Exec(`DROP TABLE devices`); err != nil {
		t.Fatalf("drop devices failed: %v", err)
	}
	recorder = serveDevice(router, http.MethodPost, "/devices/bind", `{"device_name":"MacBook","platform":"macos"}`)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("database error status = %d, want 500: %s", recorder.Code, recorder.Body.String())
	}
}

// The list returns an empty array when there is no data and 500 on a database error.
func TestListDevicesEmptyAndDatabaseError(t *testing.T) {
	initDeviceTestDB(t)

	router := newDeviceRouter("user-list", func(g *gin.RouterGroup) {
		g.GET("", ListDevices)
	})

	recorder := serveDevice(router, http.MethodGet, "/devices", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("empty list status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Data []Device `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode list failed: %v", err)
	}
	if payload.Data == nil || len(payload.Data) != 0 {
		t.Fatalf("data = %+v, want empty array", payload.Data)
	}

	if _, err := database.DB.Exec(`DROP TABLE devices`); err != nil {
		t.Fatalf("drop devices failed: %v", err)
	}
	recorder = serveDevice(router, http.MethodGet, "/devices", "")
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("database error status = %d, want 500: %s", recorder.Code, recorder.Body.String())
	}
}
