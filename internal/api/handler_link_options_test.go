package api_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestCreateURL_RedirectStatusAndPassword(t *testing.T) {
	t.Parallel()
	deps := setupTestDeps(t)

	body := mustMarshal(t, map[string]any{
		"url":             "https://example.com/protected",
		"custom_alias":    "secret-link",
		"redirect_status": 301,
		"password":        "open1234",
		"expires_in":      "7d",
	})
	rec := serve(t, deps.router, http.MethodPost, "/api/v1/urls", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d; body: %s", rec.Code, rec.Body.String())
	}

	var created struct {
		ShortCode         string `json:"short_code"`
		RedirectStatus    int    `json:"redirect_status"`
		PasswordProtected bool   `json:"password_protected"`
	}
	created = decodeJSON[struct {
		ShortCode         string `json:"short_code"`
		RedirectStatus    int    `json:"redirect_status"`
		PasswordProtected bool   `json:"password_protected"`
	}](t, rec)
	if created.RedirectStatus != 301 {
		t.Errorf("redirect_status = %d, want 301", created.RedirectStatus)
	}
	if !created.PasswordProtected {
		t.Error("password_protected = false, want true")
	}

	// Without a password the browser gets the unlock form.
	rec = serve(t, deps.router, http.MethodGet, "/secret-link", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no-password status = %d, want 401; body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Введите пароль") {
		t.Error("expected Russian password form")
	}

	// API clients can pass the password in a header.
	req := httptest.NewRequest(http.MethodGet, "/secret-link", http.NoBody)
	req.Header.Set("X-Link-Password", "open1234")
	rec = httptest.NewRecorder()
	deps.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("with-password status = %d, want 301", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "https://example.com/protected" {
		t.Errorf("Location = %q", loc)
	}
}

func TestPasswordUnlockCookie(t *testing.T) {
	t.Parallel()
	deps := setupTestDeps(t)

	rec := serve(t, deps.router, http.MethodPost, "/api/v1/urls", mustMarshal(t, map[string]any{
		"url":          "https://example.com/secret",
		"custom_alias": "locked-link",
		"password":     "open1234",
	}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d", rec.Code)
	}

	form := url.Values{"password": {"open1234"}}.Encode()
	req := httptest.NewRequest(http.MethodPost, "/locked-link/unlock", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	deps.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("unlock status = %d; body: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("unlock did not set a cookie")
	}

	req = httptest.NewRequest(http.MethodGet, "/locked-link", http.NoBody)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	deps.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("unlocked redirect status = %d, want 302", rec.Code)
	}

	// Wrong password must not set a cookie.
	bad := url.Values{"password": {"wrong"}}.Encode()
	req = httptest.NewRequest(http.MethodPost, "/locked-link/unlock", strings.NewReader(bad))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	deps.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d, want 401", rec.Code)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Error("wrong password should not set a cookie")
	}
}

func TestUpdateURL_StatusAndPassword(t *testing.T) {
	t.Parallel()
	deps := setupTestDeps(t)

	rec := serve(t, deps.router, http.MethodPost, "/api/v1/urls", mustMarshal(t, map[string]any{
		"url":          "https://example.com/update",
		"custom_alias": "update-link",
		"password":     "open1234",
	}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d", rec.Code)
	}

	rec = serve(t, deps.router, http.MethodPatch, "/api/v1/urls/update-link", mustMarshal(t, map[string]any{
		"redirect_status": 307,
		"password":        "",
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d; body: %s", rec.Code, rec.Body.String())
	}
	var updated struct {
		RedirectStatus    int  `json:"redirect_status"`
		PasswordProtected bool `json:"password_protected"`
	}
	updated = decodeJSON[struct {
		RedirectStatus    int  `json:"redirect_status"`
		PasswordProtected bool `json:"password_protected"`
	}](t, rec)
	if updated.RedirectStatus != 307 {
		t.Errorf("redirect_status = %d, want 307", updated.RedirectStatus)
	}
	if updated.PasswordProtected {
		t.Error("password_protected = true, want false after removal")
	}

	rec = serve(t, deps.router, http.MethodGet, "/update-link", nil)
	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("redirect status = %d, want 307", rec.Code)
	}
}

func TestCreateURL_InvalidRedirectStatus(t *testing.T) {
	t.Parallel()
	deps := setupTestDeps(t)

	rec := serve(t, deps.router, http.MethodPost, "/api/v1/urls", mustMarshal(t, map[string]any{
		"url":             "https://example.com",
		"redirect_status": 306,
	}))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body: %s", rec.Code, rec.Body.String())
	}
	resp := decodeJSON[errResp](t, rec)
	if resp.Error.Code != "invalid_redirect_status" {
		t.Errorf("error.code = %q", resp.Error.Code)
	}
}
