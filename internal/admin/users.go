package admin

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/anIcedAntFA/goshort/internal/auth"
)

type usersData struct {
	baseData
	Users      []userView
	Page       int
	TotalPages int
	Total      int
	PrevPage   int
	NextPage   int
	AdminCount int
}

func (h *Handler) usersPage(w http.ResponseWriter, r *http.Request) {
	page := parsePage(r)
	users, total, err := h.auth.ListUsers(r.Context(), page, 20)
	if err != nil {
		h.renderError(w, r, http.StatusInternalServerError, "Ошибка", "Не удалось загрузить пользователей.")
		return
	}
	adminCount, _ := h.auth.CountAdmins(r.Context())
	session := sessionFromContext(r.Context())

	views := make([]userView, len(users))
	for i, u := range users {
		views[i] = userView{
			ID:        u.ID,
			Email:     u.Email,
			Role:      u.Role,
			IsActive:  u.IsActive,
			CreatedAt: u.CreatedAt.Local().Format("02.01.2006 15:04"),
			IsSelf:    session != nil && session.User.ID == u.ID,
		}
	}

	totalPages, prev, next := pagination(page, 20, total)
	h.render(w, r, "users", usersData{
		baseData:   h.base(r, "Пользователи", "admin-users"),
		Users:      views,
		Page:       page,
		TotalPages: totalPages,
		Total:      total,
		PrevPage:   prev,
		NextPage:   next,
		AdminCount: adminCount,
	})
}

func (h *Handler) usersCreate(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.redirectErr(w, r, "/admin/users", "Не удалось прочитать данные формы.")
		return
	}
	role := r.FormValue("role")
	if role != auth.RoleAdmin && role != auth.RoleUser {
		role = auth.RoleUser
	}
	user, err := h.auth.CreateUser(r.Context(), r.FormValue("email"), r.FormValue("password"), role)
	if err != nil {
		h.redirectErr(w, r, "/admin/users", h.errorMessage(err))
		return
	}
	h.logger.Info("создан пользователь", "email", user.Email, "role", user.Role)
	h.redirectOK(w, r, "/admin/users", "Пользователь "+user.Email+" создан.")
}

func (h *Handler) usersRole(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		h.redirectErr(w, r, "/admin/users", "Некорректный идентификатор пользователя.")
		return
	}
	role := r.FormValue("role")
	if role != auth.RoleAdmin && role != auth.RoleUser {
		h.redirectErr(w, r, "/admin/users", "Неизвестная роль.")
		return
	}
	target, err := h.auth.GetUser(r.Context(), id)
	if err != nil {
		h.redirectErr(w, r, "/admin/users", "Пользователь не найден.")
		return
	}
	session := sessionFromContext(r.Context())
	if session != nil && target.ID == session.User.ID && role != auth.RoleAdmin {
		h.redirectErr(w, r, "/admin/users", "Нельзя снять роль администратора с самого себя.")
		return
	}
	if target.Role == auth.RoleAdmin && role != auth.RoleAdmin {
		admins, _ := h.auth.CountAdmins(r.Context())
		if admins <= 1 {
			h.redirectErr(w, r, "/admin/users", "Нельзя понизить последнего администратора.")
			return
		}
	}
	if err := h.auth.UpdateRole(r.Context(), id, role); err != nil {
		h.redirectErr(w, r, "/admin/users", h.errorMessage(err))
		return
	}
	h.redirectOK(w, r, "/admin/users", "Роль пользователя "+target.Email+" обновлена.")
}

func (h *Handler) usersActive(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		h.redirectErr(w, r, "/admin/users", "Некорректный идентификатор пользователя.")
		return
	}
	active := r.FormValue("active") == "true"
	target, err := h.auth.GetUser(r.Context(), id)
	if err != nil {
		h.redirectErr(w, r, "/admin/users", "Пользователь не найден.")
		return
	}
	session := sessionFromContext(r.Context())
	if session != nil && target.ID == session.User.ID && !active {
		h.redirectErr(w, r, "/admin/users", "Нельзя отключить собственную учётную запись.")
		return
	}
	if !active && target.Role == auth.RoleAdmin {
		admins, _ := h.auth.CountAdmins(r.Context())
		if admins <= 1 {
			h.redirectErr(w, r, "/admin/users", "Нельзя отключить последнего администратора.")
			return
		}
	}
	if err := h.auth.SetActive(r.Context(), id, active); err != nil {
		h.redirectErr(w, r, "/admin/users", h.errorMessage(err))
		return
	}
	state := "включён"
	if !active {
		state = "отключён"
	}
	h.redirectOK(w, r, "/admin/users", "Пользователь "+target.Email+" "+state+".")
}

func (h *Handler) usersPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		h.redirectErr(w, r, "/admin/users", "Некорректный идентификатор пользователя.")
		return
	}
	password := r.FormValue("password")
	if strings.TrimSpace(password) == "" {
		h.redirectErr(w, r, "/admin/users", "Введите новый пароль.")
		return
	}
	target, err := h.auth.GetUser(r.Context(), id)
	if err != nil {
		h.redirectErr(w, r, "/admin/users", "Пользователь не найден.")
		return
	}
	if err := h.auth.ResetPassword(r.Context(), id, password); err != nil {
		h.redirectErr(w, r, "/admin/users", h.errorMessage(err))
		return
	}
	_ = h.auth.RevokeSessions(r.Context(), id)
	h.logger.Info("сброшен пароль пользователя", "email", target.Email)
	h.redirectOK(w, r, "/admin/users", "Пароль пользователя "+target.Email+" изменён, его сессии завершены.")
}

func (h *Handler) usersDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		h.redirectErr(w, r, "/admin/users", "Некорректный идентификатор пользователя.")
		return
	}
	session := sessionFromContext(r.Context())
	if session != nil && session.User.ID == id {
		h.redirectErr(w, r, "/admin/users", "Нельзя удалить собственную учётную запись.")
		return
	}
	target, err := h.auth.GetUser(r.Context(), id)
	if err != nil {
		h.redirectErr(w, r, "/admin/users", "Пользователь не найден.")
		return
	}
	if err := h.auth.DeleteUser(r.Context(), id); err != nil {
		h.redirectErr(w, r, "/admin/users", h.errorMessage(err))
		return
	}
	h.logger.Info("удалён пользователь", "email", target.Email)
	h.redirectOK(w, r, "/admin/users", "Пользователь "+target.Email+" удалён.")
}

func parseID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(pathParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		return 0, false
	}
	return id, true
}
