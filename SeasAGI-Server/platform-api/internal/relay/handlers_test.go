package relay

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

// testRelayHandler builds the handler the same way cmd/root.go wires it.
func testRelayHandler() *Handler {
	return NewHandler(NewRepository(database.Writer))
}

func serveRelay(router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, req)
	return recorder
}

// Creating a gateway should validate required fields and use the default port 8318 when none is given.
func TestAdminCreateRelayGateway(t *testing.T) {
	initTestDB(t)

	router := gin.New()
	router.POST("/admin/relay-gateways", testRelayHandler().AdminCreateRelayGateway)

	body := `{"gateway_id":"gw-create","name":"Create","host":"10.0.0.1"}`
	recorder := serveRelay(router, http.MethodPost, "/admin/relay-gateways", body)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}

	var name, host, region string
	var port int
	var enabled bool
	if err := database.DB.QueryRow(
		`SELECT name, host, port, region, enabled FROM relay_gateways WHERE gateway_id = ?`, "gw-create",
	).Scan(&name, &host, &port, &region, &enabled); err != nil {
		t.Fatalf("query gateway failed: %v", err)
	}
	if name != "Create" || host != "10.0.0.1" || port != 8318 || region != "" || !enabled {
		t.Fatalf("stored gateway = %q/%q/%d/%q/%v", name, host, port, region, enabled)
	}
}

// An explicit port and region should be persisted.
func TestAdminCreateRelayGatewayExplicitFields(t *testing.T) {
	initTestDB(t)

	router := gin.New()
	router.POST("/admin/relay-gateways", testRelayHandler().AdminCreateRelayGateway)
	body := `{"gateway_id":"gw-explicit","name":"Explicit","host":"10.0.0.2","port":9000,"region":"us-east"}`
	recorder := serveRelay(router, http.MethodPost, "/admin/relay-gateways", body)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}

	var port int
	var region string
	if err := database.DB.QueryRow(
		`SELECT port, region FROM relay_gateways WHERE gateway_id = ?`, "gw-explicit",
	).Scan(&port, &region); err != nil {
		t.Fatalf("query gateway failed: %v", err)
	}
	if port != 9000 || region != "us-east" {
		t.Fatalf("stored port/region = %d/%q", port, region)
	}
}

func TestAdminCreateRelayGatewayValidationAndDuplicate(t *testing.T) {
	initTestDB(t)

	router := gin.New()
	router.POST("/admin/relay-gateways", testRelayHandler().AdminCreateRelayGateway)

	recorder := serveRelay(router, http.MethodPost, "/admin/relay-gateways", `{}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid body status = %d, want 400: %s", recorder.Code, recorder.Body.String())
	}

	mustExec(t, `INSERT INTO relay_gateways (gateway_id, name, host, port) VALUES (?, ?, ?, ?)`, "gw-dup", "Dup", "h", 8318)
	body := `{"gateway_id":"gw-dup","name":"Dup","host":"h"}`
	recorder = serveRelay(router, http.MethodPost, "/admin/relay-gateways", body)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("duplicate status = %d, want 500: %s", recorder.Code, recorder.Body.String())
	}
}

// The user-facing list returns only enabled gateways with a valid address/port; the admin list returns all of them.
func TestListRelayGatewaysHandlers(t *testing.T) {
	initTestDB(t)

	mustExec(t, `INSERT INTO relay_gateways (gateway_id, name, host, port, region, enabled) VALUES (?, ?, ?, ?, ?, 1)`, "gw_enabled", "Enabled", "127.0.0.1", 8318, "local")
	mustExec(t, `INSERT INTO relay_gateways (gateway_id, name, host, port, region, enabled) VALUES (?, ?, ?, ?, ?, 0)`, "gw_disabled", "Disabled", "127.0.0.2", 8318, "local")
	mustExec(t, `INSERT INTO relay_gateways (gateway_id, name, host, port, region, enabled) VALUES (?, ?, ?, ?, ?, 1)`, "gw_invalid", "Invalid", "", 0, "local")

	router := gin.New()
	router.GET("/relay-gateways", testRelayHandler().ListRelayGateways)
	router.GET("/admin/relay-gateways", testRelayHandler().AdminListRelayGateways)

	recorder := serveRelay(router, http.MethodGet, "/relay-gateways", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("user list status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var userPayload struct {
		Object string         `json:"object"`
		Data   []RelayGateway `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &userPayload); err != nil {
		t.Fatalf("decode user list failed: %v", err)
	}
	if userPayload.Object != "list" || len(userPayload.Data) != 1 || userPayload.Data[0].GatewayID != "gw_enabled" {
		t.Fatalf("user list = %+v", userPayload)
	}

	recorder = serveRelay(router, http.MethodGet, "/admin/relay-gateways", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("admin list status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var adminPayload struct {
		Data []AdminRelayGatewayRecord `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &adminPayload); err != nil {
		t.Fatalf("decode admin list failed: %v", err)
	}
	if len(adminPayload.Data) != 3 {
		t.Fatalf("admin list size = %d, want 3", len(adminPayload.Data))
	}
}

// Updating a gateway only overwrites fields that are explicitly provided and keeps the rest.
func TestAdminUpdateRelayGateway(t *testing.T) {
	initTestDB(t)
	mustExec(t, `INSERT INTO relay_gateways (gateway_id, name, host, port, region, enabled) VALUES (?, ?, ?, ?, ?, 1)`,
		"gw-upd", "Old", "old-host", 8318, "local")

	router := gin.New()
	router.PUT("/admin/relay-gateways/:id", testRelayHandler().AdminUpdateRelayGateway)

	body := `{"name":"New","port":9999,"enabled":false}`
	recorder := serveRelay(router, http.MethodPut, "/admin/relay-gateways/gw-upd", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}

	var name, host, region string
	var port int
	var enabled bool
	if err := database.DB.QueryRow(
		`SELECT name, host, port, region, enabled FROM relay_gateways WHERE gateway_id = ?`, "gw-upd",
	).Scan(&name, &host, &port, &region, &enabled); err != nil {
		t.Fatalf("query gateway failed: %v", err)
	}
	if name != "New" || port != 9999 || enabled {
		t.Fatalf("updated name/port/enabled = %q/%d/%v", name, port, enabled)
	}
	if host != "old-host" || region != "local" {
		t.Fatalf("untouched fields changed: host=%q region=%q", host, region)
	}

	// An empty request body means no field is updated.
	recorder = serveRelay(router, http.MethodPut, "/admin/relay-gateways/gw-upd", `{}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("empty update status = %d: %s", recorder.Code, recorder.Body.String())
	}
	if err := database.DB.QueryRow(
		`SELECT name, port, enabled FROM relay_gateways WHERE gateway_id = ?`, "gw-upd",
	).Scan(&name, &port, &enabled); err != nil {
		t.Fatalf("query gateway after empty update failed: %v", err)
	}
	if name != "New" || port != 9999 || enabled {
		t.Fatalf("empty update changed values: %q/%d/%v", name, port, enabled)
	}
}

func TestAdminUpdateRelayGatewayNotFoundAndInvalidBody(t *testing.T) {
	initTestDB(t)

	router := gin.New()
	router.PUT("/admin/relay-gateways/:id", testRelayHandler().AdminUpdateRelayGateway)

	recorder := serveRelay(router, http.MethodPut, "/admin/relay-gateways/missing", `{"name":"X"}`)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404: %s", recorder.Code, recorder.Body.String())
	}

	recorder = serveRelay(router, http.MethodPut, "/admin/relay-gateways/any", `{"name":`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid body status = %d, want 400: %s", recorder.Code, recorder.Body.String())
	}
}

func TestAdminDeleteRelayGateway(t *testing.T) {
	initTestDB(t)
	mustExec(t, `INSERT INTO relay_gateways (gateway_id, name, host, port) VALUES (?, ?, ?, ?)`, "gw-del", "Del", "h", 8318)

	router := gin.New()
	router.DELETE("/admin/relay-gateways/:id", testRelayHandler().AdminDeleteRelayGateway)
	recorder := serveRelay(router, http.MethodDelete, "/admin/relay-gateways/gw-del", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var count int
	if err := database.DB.QueryRow(`SELECT COUNT(*) FROM relay_gateways WHERE gateway_id = ?`, "gw-del").Scan(&count); err != nil {
		t.Fatalf("query count failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("gateway not deleted, count = %d", count)
	}
}

// The list and delete endpoints return 500 when the database is unavailable.
func TestRelayHandlersDatabaseErrors(t *testing.T) {
	initTestDB(t)
	mustExec(t, `DROP TABLE relay_gateways`)

	router := gin.New()
	router.GET("/relay-gateways", testRelayHandler().ListRelayGateways)
	router.GET("/admin/relay-gateways", testRelayHandler().AdminListRelayGateways)
	router.DELETE("/admin/relay-gateways/:id", testRelayHandler().AdminDeleteRelayGateway)

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/relay-gateways"},
		{http.MethodGet, "/admin/relay-gateways"},
		{http.MethodDelete, "/admin/relay-gateways/gw-x"},
	} {
		recorder := serveRelay(router, tc.method, tc.path, "")
		if recorder.Code != http.StatusInternalServerError {
			t.Fatalf("%s %s status = %d, want 500: %s", tc.method, tc.path, recorder.Code, recorder.Body.String())
		}
	}
}
