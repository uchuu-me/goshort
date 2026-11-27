package admin

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/anIcedAntFA/goshort/internal/shortener"
)

type overviewData struct {
	baseData
	Stats               shortener.Stats
	UserCount           int
	SessionCount        int
	Recent              []linkView
	RegistrationEnabled bool
	PreviewsEnabled     bool
	DefaultStatus       int
	DefaultExpiry       string
	IsAdmin             bool
}

type linksData struct {
	baseData
	Links         []linkView
	Page          int
	TotalPages    int
	Total         int
	PrevPage      int
	NextPage      int
	IsAdmin       bool
	CreateAction  string
	BackPath      string
	DefaultStatus int
	DefaultExpiry string
}

type linkEditData struct {
	baseData
	Link         linkView
	IsAdmin      bool
	UpdateAction string
	DeleteAction string
	BackPath     string
}

func (h *Handler) overview(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	stats, err := h.svc.Stats(r.Context())
	if err != nil {
		h.logger.Error("не удалось получить статистику", "error", err)
	}
	users, _ := h.auth.CountUsers(r.Context())
	sessions, _ := h.auth.CountSessions(r.Context())
	values := h.settings.Get()

	urls, _, _ := h.svc.List(r.Context(), shortener.ListOptions{Page: 1, PerPage: 8})
	h.render(w, r, "overview", overviewData{
		baseData:            h.base(r, "Обзор", "overview"),
		Stats:               stats,
		UserCount:           users,
		SessionCount:        sessions,
		Recent:              h.linkViews(urls),
		RegistrationEnabled: values.RegistrationEnabled,
		PreviewsEnabled:     values.LinkPreviewsEnabled,
		DefaultStatus:       values.DefaultRedirectStatus,
		DefaultExpiry:       values.DefaultExpiry,
		IsAdmin:             session != nil && session.User.IsAdmin(),
	})
}

func (h *Handler) dashboard(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	page := parsePage(r)
	urls, total, err := h.svc.List(r.Context(), shortener.ListOptions{
		Page:    page,
		PerPage: 20,
		OwnerID: &session.User.ID,
	})
	if err != nil {
		h.renderError(w, r, http.StatusInternalServerError, "Ошибка", "Не удалось загрузить ваши ссылки.")
		return
	}

	var clicks int64
	for _, u := range urls {
		clicks += u.ClickCount
	}

	h.render(w, r, "overview", overviewData{
		baseData:            h.base(r, "Мои ссылки", "dashboard"),
		Stats:               shortener.Stats{Links: total, TotalClicks: clicks},
		Recent:              h.linkViews(urls),
		RegistrationEnabled: h.settings.Get().RegistrationEnabled,
		PreviewsEnabled:     h.settings.Get().LinkPreviewsEnabled,
		DefaultStatus:       h.settings.Get().DefaultRedirectStatus,
		DefaultExpiry:       h.settings.Get().DefaultExpiry,
		IsAdmin:             false,
	})
}

func (h *Handler) adminLinks(w http.ResponseWriter, r *http.Request) {
	page := parsePage(r)
	urls, total, err := h.svc.List(r.Context(), shortener.ListOptions{Page: page, PerPage: 20})
	if err != nil {
		h.renderError(w, r, http.StatusInternalServerError, "Ошибка", "Не удалось загрузить ссылки.")
		return
	}
	totalPages, prev, next := pagination(page, 20, total)
	values := h.settings.Get()
	h.render(w, r, "links", linksData{
		baseData:      h.base(r, "Ссылки", "admin-links"),
		Links:         h.linkViews(urls),
		Page:          page,
		TotalPages:    totalPages,
		Total:         total,
		PrevPage:      prev,
		NextPage:      next,
		IsAdmin:       true,
		CreateAction:  "/admin/links",
		BackPath:      "/admin/links",
		DefaultStatus: values.DefaultRedirectStatus,
		DefaultExpiry: values.DefaultExpiry,
	})
}

// dashboardLinks renders the paginated list of links owned by the current user.
func (h *Handler) dashboardLinks(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	page := parsePage(r)
	urls, total, err := h.svc.List(r.Context(), shortener.ListOptions{
		Page:    page,
		PerPage: 20,
		OwnerID: &session.User.ID,
	})
	if err != nil {
		h.renderError(w, r, http.StatusInternalServerError, "Ошибка", "Не удалось загрузить ваши ссылки.")
		return
	}
	totalPages, prev, next := pagination(page, 20, total)
	values := h.settings.Get()
	h.render(w, r, "links", linksData{
		baseData:      h.base(r, "Мои ссылки", "dashboard"),
		Links:         h.linkViews(urls),
		Page:          page,
		TotalPages:    totalPages,
		Total:         total,
		PrevPage:      prev,
		NextPage:      next,
		IsAdmin:       false,
		CreateAction:  "/dashboard/links",
		BackPath:      "/dashboard/links",
		DefaultStatus: values.DefaultRedirectStatus,
		DefaultExpiry: values.DefaultExpiry,
	})
}

func (h *Handler) adminCreate(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	h.createLink(w, r, &session.User.ID, "/admin/links")
}

func (h *Handler) dashboardCreate(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	h.createLink(w, r, &session.User.ID, "/dashboard")
}

func (h *Handler) createLink(w http.ResponseWriter, r *http.Request, ownerID *int64, backPath string) {
	if err := r.ParseForm(); err != nil {
		h.redirectErr(w, r, backPath, "Не удалось прочитать данные формы.")
		return
	}
	status, _ := strconv.Atoi(r.FormValue("redirect_status"))

	url, err := h.svc.Create(r.Context(), shortener.CreateRequest{
		URL:            r.FormValue("url"),
		CustomAlias:    r.FormValue("custom_alias"),
		ExpiresIn:      r.FormValue("expires_in"),
		RedirectStatus: status,
		Password:       r.FormValue("password"),
		OwnerID:        ownerID,
	})
	if err != nil {
		h.redirectErr(w, r, backPath, h.serviceError(err))
		return
	}
	h.logger.Info("создана ссылка", "code", url.ShortCode, "owner_id", ownerID)
	h.redirectOK(w, r, backPath, "Ссылка создана: "+h.cfg.shortURL(url.ShortCode))
}

func (h *Handler) adminEdit(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	h.editLink(w, r, true, &session.User.ID)
}

func (h *Handler) dashboardEdit(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	h.editLink(w, r, false, &session.User.ID)
}

func (h *Handler) editLink(w http.ResponseWriter, r *http.Request, isAdmin bool, userID *int64) {
	code := pathCode(r)
	url, err := h.svc.GetByCodeIncludingExpired(r.Context(), code)
	if err != nil {
		h.renderError(w, r, http.StatusNotFound, "Ссылка не найдена", "Возможно, она была удалена.")
		return
	}
	if !isAdmin && !ownedBy(url, *userID) {
		h.renderError(w, r, http.StatusForbidden, "Доступ запрещён", "Это ссылка другого пользователя.")
		return
	}

	basePath := "/dashboard"
	if isAdmin {
		basePath = "/admin"
	}
	h.render(w, r, "link_edit", linkEditData{
		baseData:     h.base(r, "Изменить ссылку", "admin-links"),
		Link:         h.linkViews([]shortener.URL{*url})[0],
		IsAdmin:      isAdmin,
		UpdateAction: basePath + "/links/" + code,
		DeleteAction: basePath + "/links/" + code + "/delete",
		BackPath:     basePath + "/links",
	})
}

func (h *Handler) adminUpdate(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	h.updateLink(w, r, true, &session.User.ID)
}

func (h *Handler) dashboardUpdate(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	h.updateLink(w, r, false, &session.User.ID)
}

func (h *Handler) updateLink(w http.ResponseWriter, r *http.Request, isAdmin bool, userID *int64) {
	code := pathCode(r)
	basePath := "/dashboard"
	if isAdmin {
		basePath = "/admin"
	}
	editPath := basePath + "/links/" + code

	url, err := h.svc.GetByCodeIncludingExpired(r.Context(), code)
	if err != nil {
		h.renderError(w, r, http.StatusNotFound, "Ссылка не найдена", "Возможно, она была удалена.")
		return
	}
	if !isAdmin && !ownedBy(url, *userID) {
		h.renderError(w, r, http.StatusForbidden, "Доступ запрещён", "Это ссылка другого пользователя.")
		return
	}

	if err := r.ParseForm(); err != nil {
		h.redirectErr(w, r, editPath, "Не удалось прочитать данные формы.")
		return
	}

	req := shortener.UpdateRequest{ExpiresIn: r.FormValue("expires_in")}
	switch r.FormValue("password_mode") {
	case "remove":
		empty := ""
		req.Password = &empty
	case "set":
		password := r.FormValue("password")
		if password == "" {
			h.redirectErr(w, r, editPath, "Введите новый пароль или выберите «оставить как есть».")
			return
		}
		req.Password = &password
	}
	if status, _ := strconv.Atoi(r.FormValue("redirect_status")); status != 0 {
		req.RedirectStatus = status
	}

	if _, err := h.svc.Update(r.Context(), code, req); err != nil {
		h.redirectErr(w, r, editPath, h.serviceError(err))
		return
	}
	_ = h.cache.Delete(r.Context(), "short:"+code)
	h.logger.Info("ссылка обновлена", "code", code)
	h.redirectOK(w, r, editPath, "Изменения сохранены.")
}

func (h *Handler) adminDelete(w http.ResponseWriter, r *http.Request) {
	h.deleteLink(w, r, true, nil, "/admin/links")
}

func (h *Handler) dashboardDelete(w http.ResponseWriter, r *http.Request) {
	session := sessionFromContext(r.Context())
	h.deleteLink(w, r, false, &session.User.ID, "/dashboard")
}

func (h *Handler) deleteLink(w http.ResponseWriter, r *http.Request, isAdmin bool, userID *int64, backPath string) {
	code := pathCode(r)
	url, err := h.svc.GetByCodeIncludingExpired(r.Context(), code)
	if err != nil {
		h.redirectErr(w, r, backPath, "Ссылка не найдена.")
		return
	}
	if !isAdmin && (userID == nil || !ownedBy(url, *userID)) {
		h.redirectErr(w, r, backPath, "Нельзя удалить чужую ссылку.")
		return
	}
	if err := h.svc.Delete(r.Context(), code); err != nil {
		h.redirectErr(w, r, backPath, h.serviceError(err))
		return
	}
	_ = h.cache.Delete(r.Context(), "short:"+code)
	h.logger.Info("ссылка удалена", "code", code)
	h.redirectOK(w, r, backPath, "Ссылка «"+code+"» удалена.")
}

func (h *Handler) serviceError(err error) string {
	switch {
	case errors.Is(err, shortener.ErrAliasTaken):
		return "Этот короткий адрес уже занят."
	case errors.Is(err, shortener.ErrReservedPath):
		return "Этот короткий адрес зарезервирован системой."
	case errors.Is(err, shortener.ErrInvalidURL):
		return "Некорректный URL. Нужен адрес http:// или https:// (не локальный)."
	case errors.Is(err, shortener.ErrInvalidAlias):
		return "Короткий адрес: 3–30 символов, латиница, цифры и дефис внутри."
	case errors.Is(err, shortener.ErrInvalidExpires):
		return "Срок жизни: например 24h или 30d (от 1 часа до 365 дней), либо 0 — бессрочно."
	case errors.Is(err, shortener.ErrInvalidRedirectStatus):
		return "Код редиректа должен быть 301, 302, 307 или 308."
	case errors.Is(err, shortener.ErrInvalidPassword):
		return "Пароль ссылки должен содержать от 4 до 128 символов."
	case errors.Is(err, shortener.ErrUnsafeURL):
		return "Ссылка помечена как небезопасная."
	case errors.Is(err, shortener.ErrNotFound):
		return "Ссылка не найдена."
	default:
		return "Ошибка: " + err.Error()
	}
}

func ownedBy(url *shortener.URL, userID int64) bool {
	return url.OwnerID != nil && *url.OwnerID == userID
}

func pagination(page, perPage, total int) (totalPages, prev, next int) {
	if perPage < 1 {
		perPage = 20
	}
	totalPages = total / perPage
	if total%perPage != 0 {
		totalPages++
	}
	if totalPages < 1 {
		totalPages = 1
	}
	if page > totalPages {
		page = totalPages
	}
	prev = page - 1
	if prev < 1 {
		prev = 1
	}
	next = page + 1
	if next > totalPages {
		next = totalPages
	}
	return totalPages, prev, next
}

func (c Config) shortURL(code string) string {
	base := c.BaseURL
	for len(base) > 0 && base[len(base)-1] == '/' {
		base = base[:len(base)-1]
	}
	return base + "/" + code
}
