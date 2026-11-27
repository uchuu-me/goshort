package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"image/jpeg"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/anIcedAntFA/goshort/internal/passhash"
	"github.com/anIcedAntFA/goshort/internal/shortener"
	"github.com/go-chi/chi/v5"
	qrcode "github.com/skip2/go-qrcode"
)

// Handler holds the HTTP handler dependencies.
type Handler struct {
	svc     shortener.Service
	cache   shortener.Cache
	logger  *slog.Logger
	baseURL string

	// unlockSecret signs password-unlock cookies. It is generated per process,
	// so unlock cookies are invalidated by a restart (sessions survive).
	unlockSecret []byte
}

// NewHandler creates a new Handler.
func NewHandler(svc shortener.Service, c shortener.Cache, logger *slog.Logger, baseURL string) *Handler {
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	return &Handler{svc: svc, cache: c, logger: logger, baseURL: baseURL, unlockSecret: secret}
}

type createURLRequest struct {
	URL            string `json:"url"`
	CustomAlias    string `json:"custom_alias"`
	ExpiresIn      string `json:"expires_in"`
	RedirectStatus int    `json:"redirect_status"`
	Password       string `json:"password"`
}

type createURLResponse struct {
	ShortCode         string  `json:"short_code"`
	ShortURL          string  `json:"short_url"`
	OriginalURL       string  `json:"original_url"`
	ExpiresAt         *string `json:"expires_at"`
	CreatedAt         string  `json:"created_at"`
	RedirectStatus    int     `json:"redirect_status"`
	PasswordProtected bool    `json:"password_protected"`
	Title             string  `json:"title,omitempty"`
	Description       string  `json:"description,omitempty"`
}

type urlResponse struct {
	ShortCode         string  `json:"short_code"`
	ShortURL          string  `json:"short_url"`
	OriginalURL       string  `json:"original_url"`
	IsCustom          bool    `json:"is_custom"`
	ExpiresAt         *string `json:"expires_at"`
	CreatedAt         string  `json:"created_at"`
	ClickCount        int64   `json:"click_count"`
	RedirectStatus    int     `json:"redirect_status"`
	PasswordProtected bool    `json:"password_protected"`
	Title             string  `json:"title,omitempty"`
	Description       string  `json:"description,omitempty"`
}

type listURLsResponse struct {
	Data       []urlResponse  `json:"data"`
	Pagination paginationMeta `json:"pagination"`
}

type paginationMeta struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

// CreateURL handles POST /api/v1/urls.
func (h *Handler) CreateURL(w http.ResponseWriter, r *http.Request) {
	var req createURLRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondJSON(w, http.StatusBadRequest, errorResponse{Error: errorDetail{
			Code:    "invalid_body",
			Message: "Тело запроса не является корректным JSON",
		}})
		return
	}

	url, err := h.svc.Create(r.Context(), shortener.CreateRequest{
		URL:            req.URL,
		CustomAlias:    req.CustomAlias,
		ExpiresIn:      req.ExpiresIn,
		RedirectStatus: req.RedirectStatus,
		Password:       req.Password,
	})
	if err != nil {
		respondError(w, err)
		return
	}

	urlType := "generated"
	if url.IsCustom {
		urlType = "custom"
	}
	urlsCreatedTotal.WithLabelValues(urlType).Inc()

	respondJSON(w, http.StatusCreated, createURLResponse{
		ShortCode:         url.ShortCode,
		ShortURL:          fmt.Sprintf("%s/%s", h.baseURL, url.ShortCode),
		OriginalURL:       url.OriginalURL,
		ExpiresAt:         formatTimePtr(url.ExpiresAt),
		CreatedAt:         url.CreatedAt.Format(time.RFC3339),
		RedirectStatus:    url.RedirectStatus,
		PasswordProtected: url.HasPassword(),
		Title:             url.Title,
		Description:       url.Description,
	})
}

// redirectCacheEntry is the JSON payload stored in the cache for a redirect.
// Legacy entries containing a bare URL are still accepted and treated as 302.
type redirectCacheEntry struct {
	URL       string `json:"u"`
	Status    int    `json:"s"`
	Protected bool   `json:"p,omitempty"`
}

// Redirect handles GET /{code} using the cache-aside pattern.
// Password-protected links show an unlock form until the cookie is set.
func (h *Handler) Redirect(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")

	if cached, ok := h.cache.Get(r.Context(), "short:"+code); ok {
		entry, valid := decodeRedirectCache(cached)
		if valid && !entry.Protected {
			h.redirectAndCount(w, r, code, entry.URL, entry.Status)
			return
		}
	}

	url, err := h.svc.GetByCode(r.Context(), code)
	if err != nil {
		if errors.Is(err, shortener.ErrExpired) {
			redirectsTotal.WithLabelValues("410").Inc()
		} else {
			redirectsTotal.WithLabelValues("404").Inc()
		}
		respondError(w, err)
		return
	}

	if url.HasPassword() {
		headerPassword := r.Header.Get("X-Link-Password")
		switch {
		case headerPassword != "" && passhash.Verify(headerPassword, url.PasswordHash):
			// API clients can pass the password on every request; no cookie is needed.
		case headerPassword != "":
			passwordRedirectsTotal.WithLabelValues("failure").Inc()
			h.respondPasswordRequired(w, r, code, url, "Неверный пароль", http.StatusUnauthorized)
			return
		case h.isUnlocked(r, url):
			// Browser already entered the password.
		default:
			passwordRedirectsTotal.WithLabelValues("prompt").Inc()
			h.respondPasswordRequired(w, r, code, url, "", http.StatusUnauthorized)
			return
		}
	}

	// Only unprotected links are cached: password checks always hit the DB.
	if !url.HasPassword() {
		payload := encodeRedirectCache(redirectCacheEntry{URL: url.OriginalURL, Status: url.RedirectStatus})
		_ = h.cache.Set(r.Context(), "short:"+code, payload, cacheTTL(url))
	}

	h.redirectAndCount(w, r, code, url.OriginalURL, url.RedirectStatus)
}

// Unlock handles POST /{code}/unlock, verifies the password and sets a cookie.
func (h *Handler) Unlock(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")

	url, err := h.svc.GetByCode(r.Context(), code)
	if err != nil {
		respondError(w, err)
		return
	}

	if !url.HasPassword() {
		http.Redirect(w, r, "/"+code, http.StatusSeeOther) //nolint:gosec // code comes from a validated route
		return
	}

	password := r.FormValue("password")
	if !passhash.Verify(password, url.PasswordHash) {
		passwordRedirectsTotal.WithLabelValues("failure").Inc()
		h.renderPasswordPage(w, code, "Неверный пароль", http.StatusUnauthorized)
		return
	}

	passwordRedirectsTotal.WithLabelValues("success").Inc()
	h.setUnlockCookie(w, url)
	http.Redirect(w, r, "/"+code, http.StatusSeeOther) //nolint:gosec // code comes from a validated route
}

func (h *Handler) redirectAndCount(w http.ResponseWriter, r *http.Request, code, target string, status int) {
	if !validRedirectStatus(status) {
		status = shortener.DefaultRedirectStatus
	}

	redirectsTotal.WithLabelValues(strconv.Itoa(status)).Inc()

	// Fire-and-forget: detach from request context so cancellation on response send doesn't abort the write.
	clickCtx := context.WithoutCancel(r.Context())
	go func() {
		if err := h.svc.IncrementClicks(clickCtx, code); err != nil {
			h.logger.Warn("не удалось увеличить счётчик переходов", "code", code, "error", err)
		}
	}()

	w.Header().Set("Cache-Control", "private, max-age=0, no-cache")
	http.Redirect(w, r, target, status) //nolint:gosec // URL validated on creation
}

func validRedirectStatus(status int) bool {
	return status == 301 || status == 302 || status == 307 || status == 308
}

func encodeRedirectCache(entry redirectCacheEntry) string {
	raw, _ := json.Marshal(entry)
	return string(raw)
}

func decodeRedirectCache(raw string) (redirectCacheEntry, bool) {
	if raw == "" {
		return redirectCacheEntry{}, false
	}
	var entry redirectCacheEntry
	if err := json.Unmarshal([]byte(raw), &entry); err == nil && entry.URL != "" {
		if !validRedirectStatus(entry.Status) {
			entry.Status = shortener.DefaultRedirectStatus
		}
		return entry, true
	}
	// Backwards compatibility with the pre-JSON cache format.
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return redirectCacheEntry{URL: raw, Status: shortener.DefaultRedirectStatus}, true
	}
	return redirectCacheEntry{}, false
}

func (h *Handler) unlockCookieName(code string) string {
	return "goshort_unlock_" + code
}

func (h *Handler) unlockSignature(url *shortener.URL) string {
	mac := hmac.New(sha256.New, h.unlockSecret)
	_, _ = mac.Write([]byte(url.ShortCode))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(url.PasswordHash))
	return hex.EncodeToString(mac.Sum(nil))
}

func (h *Handler) isUnlocked(r *http.Request, url *shortener.URL) bool {
	cookie, err := r.Cookie(h.unlockCookieName(url.ShortCode))
	if err != nil {
		return false
	}
	return hmac.Equal([]byte(cookie.Value), []byte(h.unlockSignature(url)))
}

func (h *Handler) setUnlockCookie(w http.ResponseWriter, url *shortener.URL) {
	http.SetCookie(w, &http.Cookie{
		Name:     h.unlockCookieName(url.ShortCode),
		Value:    h.unlockSignature(url),
		Path:     "/" + url.ShortCode,
		MaxAge:   3600,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(h.baseURL, "https://"),
	})
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json") ||
		r.URL.Query().Get("format") == "json"
}

func (h *Handler) respondPasswordRequired(
	w http.ResponseWriter, r *http.Request, code string, _ *shortener.URL, message string, status int,
) {
	if wantsJSON(r) {
		errCode := "password_required"
		msg := "Ссылка защищена паролем"
		if message != "" {
			errCode = "invalid_password"
			msg = message
		}
		respondJSON(w, status, errorResponse{Error: errorDetail{Code: errCode, Message: msg}})
		return
	}
	h.renderPasswordPage(w, code, message, status)
}

var passwordPageTemplate = template.Must(template.New("password").Parse(`<!doctype html>
<html lang="ru">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta name="robots" content="noindex">
  <title>Ссылка защищена паролем — {{.Site}}</title>
  <style>
    :root { color-scheme: light dark; --bg:#f6f7fb; --card:#fff; --text:#16181d; --muted:#667085; --border:#e4e7ec; --brand:#4f46e5; --danger:#b42318; }
    @media (prefers-color-scheme: dark) { :root { --bg:#0b0d12; --card:#151821; --text:#f2f4f7; --muted:#98a2b3; --border:#252a36; --brand:#818cf8; --danger:#f97066; } }
    * { box-sizing:border-box; }
    body { margin:0; min-height:100vh; display:grid; place-items:center; padding:24px; background:var(--bg); color:var(--text); font:15px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif; }
    .card { width:100%; max-width:420px; background:var(--card); border:1px solid var(--border); border-radius:16px; padding:28px; box-shadow:0 12px 40px rgb(16 24 40 / .08); }
    .badge { display:inline-flex; align-items:center; gap:6px; padding:4px 10px; border-radius:999px; background:rgb(79 70 229 / .1); color:var(--brand); font-size:12px; font-weight:600; }
    h1 { margin:16px 0 6px; font-size:22px; }
    p { margin:0 0 18px; color:var(--muted); }
    label { display:block; margin-bottom:6px; font-size:13px; font-weight:600; }
    input { width:100%; padding:11px 13px; border:1px solid var(--border); border-radius:10px; background:transparent; color:var(--text); font-size:15px; }
    input:focus { outline:2px solid var(--brand); outline-offset:1px; border-color:transparent; }
    button { width:100%; margin-top:14px; padding:11px 16px; border:0; border-radius:10px; background:var(--brand); color:#fff; font-size:15px; font-weight:600; cursor:pointer; }
    button:hover { filter:brightness(1.08); }
    .error { margin:0 0 14px; padding:10px 12px; border-radius:10px; background:rgb(180 35 24 / .1); color:var(--danger); font-size:13px; }
    .code { margin-top:16px; font-size:12px; color:var(--muted); text-align:center; }
  </style>
</head>
<body>
  <main class="card">
    <span class="badge">🔒 Защищённая ссылка</span>
    <h1>Введите пароль</h1>
    <p>Чтобы перейти по ссылке <strong>{{.Code}}</strong>, нужен пароль.</p>
    {{if .Error}}<p class="error">{{.Error}}</p>{{end}}
    <form method="post" action="/{{.Code}}/unlock" autocomplete="off">
      <label for="password">Пароль</label>
      <input id="password" name="password" type="password" required autofocus>
      <button type="submit">Открыть ссылку</button>
    </form>
    <p class="code">{{.Site}} · защита паролем</p>
  </main>
</body>
</html>`))

func (h *Handler) renderPasswordPage(
	w http.ResponseWriter, code, message string, status int,
) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	w.WriteHeader(status)
	_ = passwordPageTemplate.Execute(w, struct {
		Code  string
		Error string
		Site  string
	}{
		Code:  code,
		Error: message,
		Site:  "GoShort",
	})
}

// ListURLs handles GET /api/v1/urls.
func (h *Handler) ListURLs(w http.ResponseWriter, r *http.Request) {
	page := parseIntQuery(r, "page", 1)
	perPage := parseIntQuery(r, "per_page", 20)

	urls, total, err := h.svc.List(r.Context(), shortener.ListOptions{
		Page:    page,
		PerPage: perPage,
	})
	if err != nil {
		respondError(w, err)
		return
	}

	data := make([]urlResponse, len(urls))
	for i, u := range urls {
		data[i] = toURLResponse(&u, h.baseURL)
	}

	totalPages := total / perPage
	if total%perPage != 0 {
		totalPages++
	}

	respondJSON(w, http.StatusOK, listURLsResponse{
		Data: data,
		Pagination: paginationMeta{
			Page:       page,
			PerPage:    perPage,
			Total:      total,
			TotalPages: totalPages,
		},
	})
}

// GetURL handles GET /api/v1/urls/{code}.
func (h *Handler) GetURL(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")

	url, err := h.svc.GetByCode(r.Context(), code)
	if err != nil {
		respondError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, toURLResponse(url, h.baseURL))
}

// DeleteURL handles DELETE /api/v1/urls/{code}.
func (h *Handler) DeleteURL(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")

	if err := h.svc.Delete(r.Context(), code); err != nil {
		respondError(w, err)
		return
	}

	_ = h.cache.Delete(r.Context(), "short:"+code)
	w.WriteHeader(http.StatusNoContent)
}

// HealthCheck handles GET /health.
func (h *Handler) HealthCheck(w http.ResponseWriter, _ *http.Request) {
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type batchCreateURLRequest struct {
	URLs []createURLRequest `json:"urls"`
}

type batchItemResponse struct {
	ShortCode         string       `json:"short_code,omitempty"`
	ShortURL          string       `json:"short_url,omitempty"`
	OriginalURL       string       `json:"original_url,omitempty"`
	ExpiresAt         *string      `json:"expires_at,omitempty"`
	CreatedAt         string       `json:"created_at,omitempty"`
	RedirectStatus    int          `json:"redirect_status,omitempty"`
	PasswordProtected bool         `json:"password_protected,omitempty"`
	Error             *errorDetail `json:"error,omitempty"`
}

type batchSummary struct {
	Total   int `json:"total"`
	Success int `json:"success"`
	Failed  int `json:"failed"`
}

type batchCreateURLResponse struct {
	Results []batchItemResponse `json:"results"`
	Summary batchSummary        `json:"summary"`
}

// BatchCreateURL handles POST /api/v1/urls/batch.
func (h *Handler) BatchCreateURL(w http.ResponseWriter, r *http.Request) {
	var req batchCreateURLRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondJSON(w, http.StatusBadRequest, errorResponse{Error: errorDetail{
			Code:    "invalid_body",
			Message: "Тело запроса не является корректным JSON",
		}})
		return
	}

	svcReqs := make([]shortener.CreateRequest, len(req.URLs))
	for i, u := range req.URLs {
		svcReqs[i] = shortener.CreateRequest{
			URL:            u.URL,
			CustomAlias:    u.CustomAlias,
			ExpiresIn:      u.ExpiresIn,
			RedirectStatus: u.RedirectStatus,
			Password:       u.Password,
		}
	}

	batchResults, err := h.svc.CreateBatch(r.Context(), svcReqs)
	if err != nil {
		respondError(w, err)
		return
	}

	items := make([]batchItemResponse, len(batchResults))
	var succeeded int
	for i, br := range batchResults {
		if br.Error != nil {
			items[i] = batchItemResponse{Error: toErrorDetail(br.Error)}
		} else {
			succeeded++
			urlType := "generated"
			if br.URL.IsCustom {
				urlType = "custom"
			}
			urlsCreatedTotal.WithLabelValues(urlType).Inc()
			items[i] = batchItemResponse{
				ShortCode:         br.URL.ShortCode,
				ShortURL:          fmt.Sprintf("%s/%s", h.baseURL, br.URL.ShortCode),
				OriginalURL:       br.URL.OriginalURL,
				ExpiresAt:         formatTimePtr(br.URL.ExpiresAt),
				CreatedAt:         br.URL.CreatedAt.Format(time.RFC3339),
				RedirectStatus:    br.URL.RedirectStatus,
				PasswordProtected: br.URL.HasPassword(),
			}
		}
	}

	respondJSON(w, http.StatusOK, batchCreateURLResponse{
		Results: items,
		Summary: batchSummary{
			Total:   len(batchResults),
			Success: succeeded,
			Failed:  len(batchResults) - succeeded,
		},
	})
}

type updateURLRequest struct {
	ExpiresIn      *string `json:"expires_in,omitempty"`
	RedirectStatus *int    `json:"redirect_status,omitempty"`
	// Password null/absent keeps the current password, "" removes protection.
	Password *string `json:"password,omitempty"`
}

// UpdateURL handles PATCH /api/v1/urls/{code}.
// All fields are optional; use expires_in="0" to remove the expiry and
// password="" to remove password protection.
func (h *Handler) UpdateURL(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")

	var req updateURLRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondJSON(w, http.StatusBadRequest, errorResponse{Error: errorDetail{
			Code:    "invalid_body",
			Message: "Тело запроса не является корректным JSON",
		}})
		return
	}

	update := shortener.UpdateRequest{Password: req.Password}
	if req.ExpiresIn != nil {
		update.ExpiresIn = *req.ExpiresIn
	}
	if req.RedirectStatus != nil {
		update.RedirectStatus = *req.RedirectStatus
	}

	url, err := h.svc.Update(r.Context(), code, update)
	if err != nil {
		respondError(w, err)
		return
	}

	_ = h.cache.Delete(r.Context(), "short:"+code)
	respondJSON(w, http.StatusOK, toURLResponse(url, h.baseURL))
}

// GetQRCode handles GET /api/v1/urls/{code}/qr.
// Returns a QR code image. Size is clamped to [128, 1024]. Format defaults to PNG.
func (h *Handler) GetQRCode(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")

	size := parseIntQuery(r, "size", 256)
	if size < 128 {
		size = 128
	}
	if size > 1024 {
		size = 1024
	}

	format := r.URL.Query().Get("format")
	if format == "" {
		format = "png"
	}
	switch format {
	case "png", "jpeg", "svg":
	default:
		respondJSON(w, http.StatusBadRequest, errorResponse{Error: errorDetail{
			Code:    "invalid_format",
			Message: "Формат должен быть png, jpeg или svg",
		}})
		return
	}

	if _, err := h.svc.GetByCode(r.Context(), code); err != nil {
		respondError(w, err)
		return
	}

	shortURL := fmt.Sprintf("%s/%s", h.baseURL, code)
	h.writeQRImage(w, code, shortURL, format, size)
}

func (h *Handler) writeQRImage(w http.ResponseWriter, code, shortURL, format string, size int) {
	switch format {
	case "png":
		data, err := qrcode.Encode(shortURL, qrcode.Medium, size)
		if err != nil {
			h.respondQRError(w, code, err)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(data) //nolint:errcheck,gosec

	case "jpeg":
		q, err := qrcode.New(shortURL, qrcode.Medium)
		if err != nil {
			h.respondQRError(w, code, err)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_ = jpeg.Encode(w, q.Image(size), &jpeg.Options{Quality: 90}) //nolint:errcheck,gosec

	case "svg":
		q, err := qrcode.New(shortURL, qrcode.Medium)
		if err != nil {
			h.respondQRError(w, code, err)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write(qrToSVG(q.Bitmap(), size)) //nolint:errcheck,gosec
	}
}

func qrToSVG(bitmap [][]bool, size int) []byte {
	gridLen := len(bitmap)
	moduleSize := size / gridLen
	totalSize := moduleSize * gridLen
	var buf bytes.Buffer
	fmt.Fprintf(&buf, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d">`, totalSize, totalSize)
	buf.WriteString(`<rect width="100%" height="100%" fill="white"/>`)
	for y, row := range bitmap {
		for x, black := range row {
			if black {
				fmt.Fprintf(&buf, `<rect x="%d" y="%d" width="%d" height="%d" fill="black"/>`,
					x*moduleSize, y*moduleSize, moduleSize, moduleSize)
			}
		}
	}
	buf.WriteString(`</svg>`)
	return buf.Bytes()
}

func (h *Handler) respondQRError(w http.ResponseWriter, code string, err error) {
	h.logger.Error("qr code generation failed", "code", code, "error", err)
	respondJSON(w, http.StatusInternalServerError, errorResponse{Error: errorDetail{
		Code:    "internal_error",
		Message: "Внутренняя ошибка сервера",
	}})
}

type publicCreateURLRequest struct {
	URL     string `json:"url"`
	Website string `json:"website"` // honeypot: non-empty means bot
}

// PublicCreateURL handles POST /api/v1/urls/public.
// No auth required. Forces 30-day expiry, no custom alias.
// If the honeypot field "website" is non-empty, returns a fake 201 without storing anything.
func (h *Handler) PublicCreateURL(w http.ResponseWriter, r *http.Request) {
	var req publicCreateURLRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondJSON(w, http.StatusBadRequest, errorResponse{Error: errorDetail{
			Code:    "invalid_body",
			Message: "Тело запроса не является корректным JSON",
		}})
		return
	}

	if req.Website != "" {
		expiresAt := time.Now().Add(30 * 24 * time.Hour).Format(time.RFC3339)
		respondJSON(w, http.StatusCreated, createURLResponse{
			ShortCode:      "decoy",
			ShortURL:       fmt.Sprintf("%s/decoy", h.baseURL),
			OriginalURL:    req.URL,
			ExpiresAt:      &expiresAt,
			CreatedAt:      time.Now().Format(time.RFC3339),
			RedirectStatus: shortener.DefaultRedirectStatus,
		})
		return
	}

	url, err := h.svc.Create(r.Context(), shortener.CreateRequest{
		URL:            req.URL,
		ExpiresIn:      "30d",
		RedirectStatus: shortener.DefaultRedirectStatus,
	})
	if err != nil {
		respondError(w, err)
		return
	}

	urlsCreatedTotal.WithLabelValues("generated").Inc()
	respondJSON(w, http.StatusCreated, createURLResponse{
		ShortCode:         url.ShortCode,
		ShortURL:          fmt.Sprintf("%s/%s", h.baseURL, url.ShortCode),
		OriginalURL:       url.OriginalURL,
		ExpiresAt:         formatTimePtr(url.ExpiresAt),
		CreatedAt:         url.CreatedAt.Format(time.RFC3339),
		RedirectStatus:    url.RedirectStatus,
		PasswordProtected: url.HasPassword(),
		Title:             url.Title,
		Description:       url.Description,
	})
}

func parseIntQuery(r *http.Request, key string, defaultVal int) int {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return defaultVal
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 {
		return defaultVal
	}
	return v
}

func toURLResponse(u *shortener.URL, baseURL string) urlResponse {
	return urlResponse{
		ShortCode:         u.ShortCode,
		ShortURL:          fmt.Sprintf("%s/%s", baseURL, u.ShortCode),
		OriginalURL:       u.OriginalURL,
		IsCustom:          u.IsCustom,
		ExpiresAt:         formatTimePtr(u.ExpiresAt),
		CreatedAt:         u.CreatedAt.Format(time.RFC3339),
		ClickCount:        u.ClickCount,
		RedirectStatus:    u.RedirectStatus,
		PasswordProtected: u.HasPassword(),
		Title:             u.Title,
		Description:       u.Description,
	}
}

func formatTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(time.RFC3339)
	return &s
}

// cacheTTL returns how long to cache a URL.
// The TTL is capped at 24 hours and aligned to the URL's expiry so we never
// serve an expired URL from cache.
func cacheTTL(u *shortener.URL) time.Duration {
	const defaultTTL = 24 * time.Hour
	if u.ExpiresAt == nil {
		return defaultTTL
	}
	remaining := time.Until(*u.ExpiresAt)
	if remaining <= 0 {
		return 0
	}
	if remaining > defaultTTL {
		return defaultTTL
	}
	return remaining
}
