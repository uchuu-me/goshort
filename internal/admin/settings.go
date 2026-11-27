package admin

import (
	"net/http"
	"strconv"

	"github.com/anIcedAntFA/goshort/internal/settings"
)

type settingsData struct {
	baseData
	Values     settings.Values
	AdminEmail string
}

func (h *Handler) settingsPage(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	h.render(w, r, "settings", settingsData{
		baseData:   h.base(r, "Настройки", "admin-settings"),
		Values:     h.settings.Get(),
		AdminEmail: session.User.Email,
	})
}

func (h *Handler) settingsSave(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.redirectErr(w, r, "/admin/settings", "Не удалось прочитать данные формы.")
		return
	}
	status, _ := strconv.Atoi(r.FormValue("default_redirect_status"))
	next := settings.Values{
		RegistrationEnabled:   r.FormValue("registration_enabled") == "on",
		LinkPreviewsEnabled:   r.FormValue("link_previews_enabled") == "on",
		DefaultRedirectStatus: status,
		DefaultExpiry:         r.FormValue("default_expiry"),
		Language:              r.FormValue("language"),
		SiteName:              r.FormValue("site_name"),
	}
	if err := h.settings.Save(r.Context(), next); err != nil {
		h.redirectErr(w, r, "/admin/settings", err.Error())
		return
	}
	h.logger.Info("настройки сохранены",
		"registration_enabled", next.RegistrationEnabled,
		"link_previews_enabled", next.LinkPreviewsEnabled,
		"default_redirect_status", next.DefaultRedirectStatus,
		"default_expiry", next.DefaultExpiry,
	)
	h.redirectOK(w, r, "/admin/settings", "Настройки сохранены.")
}

func (h *Handler) settingsPassword(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	if err := r.ParseForm(); err != nil {
		h.redirectErr(w, r, "/admin/settings", "Не удалось прочитать данные формы.")
		return
	}
	current := r.FormValue("current_password")
	next := r.FormValue("new_password")
	confirm := r.FormValue("new_password_confirm")
	if next != confirm {
		h.redirectErr(w, r, "/admin/settings", "Новый пароль и подтверждение не совпадают.")
		return
	}
	if err := h.auth.ChangePassword(r.Context(), session.User.ID, current, next); err != nil {
		h.redirectErr(w, r, "/admin/settings", h.errorMessage(err))
		return
	}
	_ = h.auth.RevokeSessions(r.Context(), session.User.ID)
	h.clearSessionCookie(w)
	h.logger.Info("администратор сменил пароль", "email", session.User.Email)
	h.redirectOK(w, r, "/login", "Пароль изменён. Войдите заново.")
}
