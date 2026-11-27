// Package admin implements the server-rendered Russian admin panel, login,
// registration and the per-user dashboard.
package admin

import (
	"context"
	"crypto/subtle"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/anIcedAntFA/goshort/internal/api"
	"github.com/anIcedAntFA/goshort/internal/auth"
	"github.com/anIcedAntFA/goshort/internal/settings"
	"github.com/anIcedAntFA/goshort/internal/shortener"
	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

//go:embed templates/*.html static/*
var assets embed.FS

const sessionCookieName = "goshort_session"

var adminLoginsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "goshort_admin_logins_total",
		Help: "Login, registration and logout attempts in the web panel by result",
	},
	[]string{"result"},
)

// Config carries display-only information for the panel.
type Config struct {
	BaseURL       string
	Version       string
	StorageDriver string
	CacheDriver   string
}

// Handler serves the admin panel and dashboard.
type Handler struct {
	svc      shortener.Service
	cache    shortener.Cache
	auth     *auth.Service
	settings *settings.Service
	logger   *slog.Logger
	cfg      Config

	templates map[string]*template.Template
}

type ctxKey int

const sessionContextKey ctxKey = iota

type sessionContext struct {
	User   *auth.User
	CSRF   string
	Token  string
	Expiry time.Time
}

// NewHandler parses embedded templates and returns an admin handler.
func NewHandler(
	svc shortener.Service,
	cache shortener.Cache,
	authSvc *auth.Service,
	settingsSvc *settings.Service,
	logger *slog.Logger,
	cfg Config,
) (*Handler, error) {
	h := &Handler{
		svc:       svc,
		cache:     cache,
		auth:      authSvc,
		settings:  settingsSvc,
		logger:    logger,
		cfg:       cfg,
		templates: make(map[string]*template.Template),
	}

	funcs := template.FuncMap{
		"fmtTime": func(t time.Time) string { return t.Local().Format("02.01.2006 15:04") },
		"fmtTimePtr": func(t *time.Time) string {
			if t == nil {
				return "бессрочно"
			}
			return t.Local().Format("02.01.2006 15:04")
		},
		"statusLabel": statusLabel,
		"roleLabel":   roleLabel,
	}

	pages := []string{
		"overview", "links", "link_edit", "users", "settings", "help",
		"login", "register", "error",
	}
	for _, page := range pages {
		t, err := template.New("layout").Funcs(funcs).ParseFS(
			assets, "templates/layout.html", "templates/"+page+".html",
		)
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", page, err)
		}
		h.templates[page] = t
	}

	return h, nil
}

// RegisterRoutes mounts all panel routes on the application router.
func (h *Handler) RegisterRoutes(r chi.Router) {
	staticFS, err := fs.Sub(assets, "static")
	if err != nil {
		panic(fmt.Sprintf("admin: static fs: %v", err))
	}
	r.Handle("/admin/static/*", http.StripPrefix("/admin/static/", http.FileServer(http.FS(staticFS))))

	r.Get("/", h.home)
	r.Get("/login", h.loginPage)
	r.With(api.RateLimitMiddleware(true, 10)).Post("/login", h.loginSubmit)
	r.Get("/register", h.registerPage)
	r.With(api.RateLimitMiddleware(true, 10)).Post("/register", h.registerSubmit)

	r.Group(func(r chi.Router) {
		r.Use(h.requireAuth)
		r.With(h.verifyCSRF).Post("/logout", h.logout)

		r.Get("/dashboard", h.dashboard)
		r.Get("/dashboard/links", h.dashboardLinks)
		r.With(h.verifyCSRF).Post("/dashboard/links", h.dashboardCreate)
		r.Get("/dashboard/links/{code}", h.dashboardEdit)
		r.With(h.verifyCSRF).Post("/dashboard/links/{code}", h.dashboardUpdate)
		r.With(h.verifyCSRF).Post("/dashboard/links/{code}/delete", h.dashboardDelete)
	})

	r.Group(func(r chi.Router) {
		r.Use(h.requireAdmin)
		r.Get("/admin", h.overview)
		r.Get("/admin/links", h.adminLinks)
		r.With(h.verifyCSRF).Post("/admin/links", h.adminCreate)
		r.Get("/admin/links/{code}", h.adminEdit)
		r.With(h.verifyCSRF).Post("/admin/links/{code}", h.adminUpdate)
		r.With(h.verifyCSRF).Post("/admin/links/{code}/delete", h.adminDelete)
		r.Get("/admin/users", h.usersPage)
		r.With(h.verifyCSRF).Post("/admin/users", h.usersCreate)
		r.With(h.verifyCSRF).Post("/admin/users/{id}/role", h.usersRole)
		r.With(h.verifyCSRF).Post("/admin/users/{id}/active", h.usersActive)
		r.With(h.verifyCSRF).Post("/admin/users/{id}/password", h.usersPassword)
		r.With(h.verifyCSRF).Post("/admin/users/{id}/delete", h.usersDelete)
		r.Get("/admin/settings", h.settingsPage)
		r.With(h.verifyCSRF).Post("/admin/settings", h.settingsSave)
		r.With(h.verifyCSRF).Post("/admin/settings/password", h.settingsPassword)
		r.Get("/admin/help", h.helpPage)
	})
}

func (h *Handler) home(w http.ResponseWriter, r *http.Request) {
	session := h.loadSession(r)
	if session == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if session.User.IsAdmin() {
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}

// Base template data and helpers.

type baseData struct {
	Title         string
	Active        string
	Site          string
	Version       string
	StorageDriver string
	CacheDriver   string
	User          *auth.User
	CSRF          string
	Flash         string
	FlashError    string
}

type errorData struct {
	baseData
	Status  int
	Heading string
	Message string
}

type linkView struct {
	Code        string
	ShortURL    string
	OriginalURL string
	Title       string
	Description string
	Clicks      int64
	CreatedAt   string
	ExpiresAt   string
	Expired     bool
	HasPassword bool
	IsCustom    bool
	Status      int
	OwnerID     *int64
}

type userView struct {
	ID        int64
	Email     string
	Role      string
	IsActive  bool
	CreatedAt string
	IsSelf    bool
}

func (h *Handler) base(r *http.Request, title, active string) baseData {
	data := baseData{
		Title:         title,
		Active:        active,
		Site:          h.settings.Get().SiteName,
		Version:       h.cfg.Version,
		StorageDriver: h.cfg.StorageDriver,
		CacheDriver:   h.cfg.CacheDriver,
	}
	if session := sessionFromContext(r.Context()); session != nil {
		data.User = session.User
		data.CSRF = session.CSRF
	}
	if ok, msg := flashFromQuery(r, "ok"); ok {
		data.Flash = msg
	}
	if ok, msg := flashFromQuery(r, "err"); ok {
		data.FlashError = msg
	}
	return data
}

func (h *Handler) render(w http.ResponseWriter, r *http.Request, page string, data any) {
	h.renderStatus(w, r, page, data, http.StatusOK)
}

func (h *Handler) renderStatus(w http.ResponseWriter, r *http.Request, page string, data any, status int) {
	t, ok := h.templates[page]
	if !ok {
		http.Error(w, "шаблон не найден", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.WriteHeader(status)
	if err := t.ExecuteTemplate(w, "layout", data); err != nil {
		h.logger.Error("не удалось отрисовать шаблон", "page", page, "error", err)
	}
}

func (h *Handler) renderError(w http.ResponseWriter, r *http.Request, status int, heading, message string) {
	h.renderStatus(w, r, "error", errorData{
		baseData: h.base(r, heading, ""),
		Status:   status,
		Heading:  heading,
		Message:  message,
	}, status)
}

// Session handling.

func (h *Handler) loadSession(r *http.Request) *sessionContext {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || cookie.Value == "" {
		return nil
	}
	validated, err := h.auth.ValidateSession(r.Context(), cookie.Value)
	if err != nil {
		return nil
	}
	return &sessionContext{
		User:   validated.User,
		CSRF:   validated.CSRF,
		Token:  cookie.Value,
		Expiry: validated.ExpiresAt,
	}
}

func (h *Handler) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session := h.loadSession(r)
		if session == nil {
			h.clearSessionCookie(w)
			next := url.QueryEscape(r.URL.RequestURI())
			http.Redirect(w, r, "/login?next="+next, http.StatusSeeOther)
			return
		}
		ctx := context.WithValue(r.Context(), sessionContextKey, session)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (h *Handler) requireAdmin(next http.Handler) http.Handler {
	return h.requireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session := sessionFromContext(r.Context())
		if session == nil || !session.User.IsAdmin() {
			h.renderError(w, r, http.StatusForbidden, "Доступ запрещён",
				"Эта страница доступна только администратору.")
			return
		}
		next.ServeHTTP(w, r)
	}))
}

func sessionFromContext(ctx context.Context) *sessionContext {
	session, _ := ctx.Value(sessionContextKey).(*sessionContext)
	return session
}

func (h *Handler) verifyCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session := sessionFromContext(r.Context())
		if session == nil {
			http.Error(w, "сессия не найдена", http.StatusForbidden)
			return
		}
		if err := r.ParseForm(); err != nil {
			h.renderError(w, r, http.StatusBadRequest, "Некорректная форма", "Не удалось прочитать данные формы.")
			return
		}
		token := r.FormValue("csrf_token")
		if subtle.ConstantTimeCompare([]byte(token), []byte(session.CSRF)) != 1 {
			h.renderError(w, r, http.StatusForbidden, "Форма устарела",
				"Обновите страницу и попробуйте снова (CSRF-токен не совпал).")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   30 * 24 * 60 * 60,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(h.cfg.BaseURL, "https://"),
	})
}

func (h *Handler) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(h.cfg.BaseURL, "https://"),
	})
}

// Template helpers.

func (h *Handler) linkViews(urls []shortener.URL) []linkView {
	views := make([]linkView, len(urls))
	now := time.Now()
	for i, u := range urls {
		views[i] = linkView{
			Code:        u.ShortCode,
			ShortURL:    strings.TrimRight(h.cfg.BaseURL, "/") + "/" + u.ShortCode,
			OriginalURL: u.OriginalURL,
			Title:       u.Title,
			Description: u.Description,
			Clicks:      u.ClickCount,
			CreatedAt:   u.CreatedAt.Local().Format("02.01.2006 15:04"),
			ExpiresAt:   formatExpiry(u.ExpiresAt),
			Expired:     u.ExpiresAt != nil && now.After(*u.ExpiresAt),
			HasPassword: u.HasPassword(),
			IsCustom:    u.IsCustom,
			Status:      u.RedirectStatus,
			OwnerID:     u.OwnerID,
		}
	}
	return views
}

func formatExpiry(t *time.Time) string {
	if t == nil {
		return "бессрочно"
	}
	return t.Local().Format("02.01.2006 15:04")
}

func statusLabel(status int) string {
	switch status {
	case 301:
		return "301 (постоянный)"
	case 307:
		return "307 (временный)"
	case 308:
		return "308 (постоянный)"
	default:
		return "302 (временный)"
	}
}

func roleLabel(role string) string {
	if role == auth.RoleAdmin {
		return "Администратор"
	}
	return "Пользователь"
}

// Flash and redirect helpers.

func flashFromQuery(r *http.Request, key string) (bool, string) {
	msg := r.URL.Query().Get(key)
	if msg == "" {
		return false, ""
	}
	return true, msg
}

func (h *Handler) redirectFlash(w http.ResponseWriter, r *http.Request, path, key, message string) {
	u, err := url.Parse(path)
	if err != nil {
		http.Redirect(w, r, path, http.StatusSeeOther)
		return
	}
	q := u.Query()
	q.Set(key, message)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

func (h *Handler) redirectOK(w http.ResponseWriter, r *http.Request, path, message string) {
	h.redirectFlash(w, r, path, "ok", message)
}

func (h *Handler) redirectErr(w http.ResponseWriter, r *http.Request, path, message string) {
	h.redirectFlash(w, r, path, "err", message)
}

func (h *Handler) errorMessage(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, auth.ErrInvalidCredentials):
		return "Неверный email или пароль."
	case errors.Is(err, auth.ErrInactive):
		return "Учётная запись отключена. Обратитесь к администратору."
	case errors.Is(err, auth.ErrEmailTaken):
		return "Этот email уже зарегистрирован."
	case errors.Is(err, auth.ErrInvalidEmail):
		return "Некорректный email."
	case errors.Is(err, auth.ErrWeakPassword):
		return strings.TrimPrefix(err.Error(), "weak password: ")
	case errors.Is(err, auth.ErrUserNotFound):
		return "Пользователь не найден."
	default:
		return err.Error()
	}
}

func pathCode(r *http.Request) string {
	return chi.URLParam(r, "code")
}

func pathParam(r *http.Request, name string) string {
	return chi.URLParam(r, name)
}

func parsePage(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || n < 1 {
		return 1
	}
	return n
}
