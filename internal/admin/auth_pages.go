package admin

import (
	"net/http"
	"strings"
)

type authPageData struct {
	baseData
	Email               string
	Next                string
	RegistrationEnabled bool
	Heading             string
	Subtitle            string
}

func (h *Handler) loginPage(w http.ResponseWriter, r *http.Request) {
	if session := h.loadSession(r); session != nil {
		h.redirectAfterLogin(w, r, session.User.IsAdmin(), "")
		return
	}
	h.render(w, r, "login", authPageData{
		baseData:            h.base(r, "Вход", ""),
		Next:                safeNext(r.URL.Query().Get("next")),
		RegistrationEnabled: h.settings.Get().RegistrationEnabled,
		Heading:             "Вход в GoShort",
		Subtitle:            "Админ-панель и личный кабинет",
	})
}

func (h *Handler) loginSubmit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.renderError(w, r, http.StatusBadRequest, "Некорректная форма", "Не удалось прочитать данные формы.")
		return
	}

	email := strings.TrimSpace(r.FormValue("email"))
	password := r.FormValue("password")
	next := safeNext(r.FormValue("next"))

	user, token, _, err := h.auth.Login(r.Context(), email, password)
	if err != nil {
		adminLoginsTotal.WithLabelValues("failure").Inc()
		h.logger.Warn("неудачный вход", "email", email, "remote_addr", r.RemoteAddr)
		h.renderStatus(w, r, "login", authPageData{
			baseData:            withError(h.base(r, "Вход", ""), h.errorMessage(err)),
			Email:               email,
			Next:                next,
			RegistrationEnabled: h.settings.Get().RegistrationEnabled,
			Heading:             "Вход в GoShort",
			Subtitle:            "Админ-панель и личный кабинет",
		}, http.StatusUnauthorized)
		return
	}

	adminLoginsTotal.WithLabelValues("success").Inc()
	h.setSessionCookie(w, token)
	h.logger.Info("вход выполнен", "email", user.Email, "role", user.Role)
	h.redirectAfterLogin(w, r, user.IsAdmin(), next)
}

func (h *Handler) redirectAfterLogin(w http.ResponseWriter, r *http.Request, isAdmin bool, next string) {
	if next != "" {
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	}
	if isAdmin {
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}

func (h *Handler) registerPage(w http.ResponseWriter, r *http.Request) {
	if session := h.loadSession(r); session != nil {
		h.redirectAfterLogin(w, r, session.User.IsAdmin(), "")
		return
	}
	values := h.settings.Get()
	h.render(w, r, "register", authPageData{
		baseData:            h.base(r, "Регистрация", ""),
		RegistrationEnabled: values.RegistrationEnabled,
		Heading:             "Создание аккаунта",
		Subtitle:            "Регистрация в " + values.SiteName,
	})
}

func (h *Handler) registerSubmit(w http.ResponseWriter, r *http.Request) {
	values := h.settings.Get()
	if !values.RegistrationEnabled {
		adminLoginsTotal.WithLabelValues("register_disabled").Inc()
		h.renderError(w, r, http.StatusForbidden, "Регистрация отключена",
			"Администратор отключил самостоятельную регистрацию. Попросите его создать аккаунт.")
		return
	}

	if err := r.ParseForm(); err != nil {
		h.renderError(w, r, http.StatusBadRequest, "Некорректная форма", "Не удалось прочитать данные формы.")
		return
	}

	email := strings.TrimSpace(r.FormValue("email"))
	password := r.FormValue("password")
	confirm := r.FormValue("password_confirm")

	renderForm := func(status int, message string) {
		h.renderStatus(w, r, "register", authPageData{
			baseData:            withError(h.base(r, "Регистрация", ""), message),
			Email:               email,
			RegistrationEnabled: true,
			Heading:             "Создание аккаунта",
			Subtitle:            "Регистрация в " + values.SiteName,
		}, status)
	}

	if password != confirm {
		renderForm(http.StatusBadRequest, "Пароли не совпадают.")
		return
	}

	user, err := h.auth.Register(r.Context(), email, password)
	if err != nil {
		adminLoginsTotal.WithLabelValues("register_failure").Inc()
		renderForm(http.StatusBadRequest, h.errorMessage(err))
		return
	}

	token, _, err := h.auth.CreateSession(r.Context(), user.ID)
	if err != nil {
		h.logger.Error("не удалось создать сессию", "error", err)
		h.renderError(w, r, http.StatusInternalServerError, "Ошибка", "Не удалось создать сессию.")
		return
	}

	adminLoginsTotal.WithLabelValues("register_success").Inc()
	h.setSessionCookie(w, token)
	h.logger.Info("зарегистрирован новый пользователь", "email", user.Email)
	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	if session != nil {
		if err := h.auth.Logout(r.Context(), session.Token); err != nil {
			h.logger.Warn("не удалось завершить сессию", "error", err)
		}
	}
	h.clearSessionCookie(w)
	adminLoginsTotal.WithLabelValues("logout").Inc()
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") ||
		strings.Contains(next, "\\") {
		return ""
	}
	return next
}

func withError(data baseData, message string) baseData {
	data.FlashError = message
	return data
}
