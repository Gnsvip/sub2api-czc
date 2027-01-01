package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type menuViewerStub struct {
	service.UserRepository
	user service.User
}

func (s *menuViewerStub) GetByID(_ context.Context, id int64) (*service.User, error) {
	if id != s.user.ID {
		return nil, service.ErrUserNotFound
	}
	return &s.user, nil
}

func TestPersonalMenuUserAccess(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	viewer := &menuViewerStub{user: service.User{ID: 17, Status: service.StatusActive, Balance: 10000}}
	h := NewPersonalMenuHandler(service.NewPersonalMenuService(repository.NewPersonalMenuRepository(db), viewer))
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if c.GetHeader("X-Test-Session") == "1" {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 17})
		}
	})
	router.GET("/personal-menu", h.List)
	router.GET("/personal-menu/:id", h.GetByID)
	get := func(path string, signedIn bool, code int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if signedIn {
			req.Header.Set("X-Test-Session", "1")
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		require.Equal(t, code, res.Code, res.Body.String())
		require.Equal(t, "private, no-store", res.Header().Get("Cache-Control"))
		return res.Body.String()
	}
	get("/personal-menu", false, http.StatusUnauthorized)
	get("/personal-menu/3", false, http.StatusUnauthorized)
	columns := []string{"id", "title", "icon", "audience", "mode", "sort_order", "enabled"}
	for _, vip := range []bool{false, true} {
		viewer.user.IsVIP = vip
		rows := sqlmock.NewRows(columns).
			AddRow(1, "Public", "book", "all", "page", 0, true).
			AddRow(2, "Standard", "users", "standard", "popup", 1, true).
			AddRow(3, "Group", "gift", "svip", "link", 1, true).
			AddRow(4, "Disabled", "mail", "all", "page", 2, false).
			AddRow(5, "Missing", "mail", "", "page", 2, true).
			AddRow(6, "Unknown", "mail", "unknown", "page", 2, true)
		mock.ExpectQuery("SELECT id, title, icon, audience, mode, sort_order, enabled FROM personal_menu_items ORDER BY sort_order, id").WillReturnRows(rows)
		body := get("/personal-menu?is_vip=true", true, http.StatusOK)
		var result struct {
			Data []map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &result))
		require.Len(t, result.Data, 2)
		require.Equal(t, "Public", result.Data[0]["title"])
		want := "Standard"
		if vip {
			want = "Group"
		}
		require.Equal(t, want, result.Data[1]["title"])
		for _, row := range result.Data {
			require.ElementsMatch(t, []string{"id", "title", "icon", "audience", "mode"}, menuResponseFields(row))
		}
	}

	// A user who saw an entry earlier may have lost SVIP before opening it.
	for _, tc := range []struct {
		vip, enabled, exists bool
		code                 int
	}{
		{false, true, true, 404}, {true, false, true, 404}, {true, true, false, 404}, {true, true, true, 200},
	} {
		viewer.user.IsVIP = tc.vip
		rows := sqlmock.NewRows(append(columns, "content", "url", "copy_text", "image_data"))
		if tc.exists {
			rows.AddRow(3, "Group", "gift", "svip", "link", 1, tc.enabled, "", "https://example.org/private", "", "")
		}
		mock.ExpectQuery("SELECT .* FROM personal_menu_items WHERE id").WithArgs(int64(3)).WillReturnRows(rows)
		body := get("/personal-menu/3", true, tc.code)
		if tc.code == 200 {
			require.Contains(t, body, "https://example.org/private")
			require.NotContains(t, body, "sort_order")
			require.NotContains(t, body, "enabled")
		} else {
			require.NotContains(t, body, "Group")
			require.NotContains(t, body, "example.org")
			require.Contains(t, body, "PERSONAL_MENU_NOT_FOUND")
		}
	}
	viewer.user.Status = "disabled"
	get("/personal-menu/3", true, http.StatusForbidden)
	require.NoError(t, mock.ExpectationsWereMet())
}

func menuResponseFields(row map[string]any) []string {
	fields := make([]string, 0, len(row))
	for key := range row {
		fields = append(fields, key)
	}
	return fields
}

func TestPersonalMenuAdminWrites(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	h := admin.NewPersonalMenuHandler(service.NewPersonalMenuService(repository.NewPersonalMenuRepository(db), nil))
	router := gin.New()
	router.POST("/menu", h.Create)
	router.PUT("/menu/:id", h.Update)
	router.PATCH("/menu/:id/enabled", h.SetEnabled)
	router.DELETE("/menu/:id", h.Delete)
	write := func(method, path, body string, code int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		require.Equal(t, code, res.Code, res.Body.String())
		return res.Body.String()
	}
	payload := `{"id":99,"title":"  Group ","icon":"users","mode":"popup","audience":"svip","sort_order":9,"enabled":true,"copy_text":"123"}`
	mock.ExpectQuery("INSERT INTO personal_menu_items").WithArgs("Group", "users", "svip", "popup", 9, true, "", "", "123", "").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	require.Contains(t, write("POST", "/menu", payload, 200), `"id":7`)
	mock.ExpectExec("UPDATE personal_menu_items SET title").WithArgs("Group", "users", "svip", "popup", 9, true, "", "", "123", "", int64(7)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.Contains(t, write("PUT", "/menu/7", payload, 200), `"id":7`)
	write("POST", "/menu", strings.Replace(payload, "svip", "", 1), 400)
	write("POST", "/menu", strings.Replace(payload, "svip", "unknown", 1), 400)
	write("POST", "/menu", strings.Replace(payload, "popup", "link", 1), 400)

	var pngBytes bytes.Buffer
	require.NoError(t, png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 8, 8))))
	qr := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes.Bytes())
	imagePayload := strings.Replace(payload, `"copy_text":"123"`, `"image_data":"`+qr+`"`, 1)
	write("POST", "/menu", strings.Replace(imagePayload, "image/png", "image/jpeg", 1), 400)
	mock.ExpectExec("UPDATE personal_menu_items SET title").WithArgs("Group", "users", "svip", "popup", 9, true, "", "", "", qr, int64(7)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	write("PUT", "/menu/7", imagePayload, 200)

	linkPayload := strings.Replace(strings.Replace(payload, "popup", "link", 1), `"copy_text":"123"`, `"url":"https://example.org/join"`, 1)
	mock.ExpectExec("UPDATE personal_menu_items SET title").WithArgs("Group", "users", "svip", "link", 9, true, "", "https://example.org/join", "", "", int64(7)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	write("PUT", "/menu/7", linkPayload, 200)
	write("PATCH", "/menu/7/enabled", "{}", 400)
	mock.ExpectExec("UPDATE personal_menu_items SET enabled").WithArgs(false, int64(7)).WillReturnResult(sqlmock.NewResult(0, 1))
	write("PATCH", "/menu/7/enabled", `{"enabled":false}`, 200)
	for _, count := range []int64{1, 0} {
		mock.ExpectExec("DELETE FROM personal_menu_items").WithArgs(int64(7)).WillReturnResult(sqlmock.NewResult(0, count))
		code := 200
		if count == 0 {
			code = 404
		}
		write("DELETE", "/menu/7", "", code)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestPersonalMenuRejectsInvalidContent(t *testing.T) {
	svc := service.NewPersonalMenuService(nil, nil)
	for _, url := range []string{"http://example.org", "javascript:alert(1)", "https://user:pass@example.org", "//example.org", "https:///path", "https://example.org/a b"} {
		item := service.PersonalMenuItem{}
		item.Title, item.Icon, item.Mode, item.Audience, item.URL = "Group", "users", "link", "svip", url
		_, err := svc.Create(context.Background(), item)
		require.ErrorIs(t, err, service.ErrPersonalMenuInvalid)
	}
	var pngBytes bytes.Buffer
	require.NoError(t, png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 4097, 1))))
	tooWide := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes.Bytes())
	for _, data := range []string{"", "data:image/svg+xml;base64,PHN2Zy8+", "data:image/png;base64,AAAA", tooWide,
		"data:image/png;base64," + base64.StdEncoding.EncodeToString(make([]byte, (1<<20)+1))} {
		item := service.PersonalMenuItem{}
		item.Title, item.Icon, item.Mode, item.Audience, item.ImageData = "Group", "users", "page", "svip", data
		_, err := svc.Create(context.Background(), item)
		require.ErrorIs(t, err, service.ErrPersonalMenuInvalid)
	}
}
