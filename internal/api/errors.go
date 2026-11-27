// Package api implements the HTTP handler layer for GoShort.
package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/anIcedAntFA/goshort/internal/shortener"
)

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type errorResponse struct {
	Error errorDetail `json:"error"`
}

func respondJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func respondError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, shortener.ErrNotFound):
		respondJSON(w, http.StatusNotFound, errorResponse{Error: errorDetail{
			Code:    "not_found",
			Message: "Короткая ссылка не найдена",
		}})
	case errors.Is(err, shortener.ErrExpired):
		respondJSON(w, http.StatusGone, errorResponse{Error: errorDetail{
			Code:    "expired",
			Message: "Срок действия короткой ссылки истёк",
		}})
	case errors.Is(err, shortener.ErrAliasTaken):
		respondJSON(w, http.StatusConflict, errorResponse{Error: errorDetail{
			Code:    "alias_taken",
			Message: "Этот короткий адрес уже занят",
		}})
	case errors.Is(err, shortener.ErrReservedPath):
		respondJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: errorDetail{
			Code:    "reserved_path",
			Message: "Этот короткий адрес зарезервирован системой",
		}})
	case errors.Is(err, shortener.ErrInvalidURL):
		respondJSON(w, http.StatusBadRequest, errorResponse{Error: errorDetail{
			Code:    "invalid_url",
			Message: "Некорректный URL",
		}})
	case errors.Is(err, shortener.ErrInvalidAlias):
		respondJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: errorDetail{
			Code:    "invalid_alias",
			Message: "Некорректный короткий адрес: 3–30 символов, буквы, цифры и дефис внутри",
		}})
	case errors.Is(err, shortener.ErrInvalidExpires):
		respondJSON(w, http.StatusBadRequest, errorResponse{Error: errorDetail{
			Code:    "invalid_expires",
			Message: "Некорректный срок жизни: используйте, например, 24h или 30d",
		}})
	case errors.Is(err, shortener.ErrInvalidRedirectStatus):
		respondJSON(w, http.StatusBadRequest, errorResponse{Error: errorDetail{
			Code:    "invalid_redirect_status",
			Message: "Код редиректа должен быть 301, 302, 307 или 308",
		}})
	case errors.Is(err, shortener.ErrInvalidPassword):
		respondJSON(w, http.StatusBadRequest, errorResponse{Error: errorDetail{
			Code:    "invalid_password",
			Message: "Пароль ссылки должен содержать от 4 до 128 символов",
		}})
	case errors.Is(err, shortener.ErrBatchTooLarge):
		respondJSON(w, http.StatusBadRequest, errorResponse{Error: errorDetail{
			Code:    "batch_too_large",
			Message: "Пакет не может содержать больше 50 ссылок",
		}})
	case errors.Is(err, shortener.ErrBatchEmpty):
		respondJSON(w, http.StatusBadRequest, errorResponse{Error: errorDetail{
			Code:    "batch_empty",
			Message: "Пакет должен содержать хотя бы одну ссылку",
		}})
	case errors.Is(err, shortener.ErrUnsafeURL):
		respondJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: errorDetail{
			Code:    "unsafe_url",
			Message: "Ссылка помечена как небезопасная",
		}})
	default:
		slog.Error("внутренняя ошибка сервера", "error", err)
		respondJSON(w, http.StatusInternalServerError, errorResponse{Error: errorDetail{
			Code:    "internal_error",
			Message: "Внутренняя ошибка сервера",
		}})
	}
}

// toErrorDetail converts an error into the JSON error detail used in batch responses.
func toErrorDetail(err error) *errorDetail {
	switch {
	case errors.Is(err, shortener.ErrInvalidURL):
		return &errorDetail{Code: "invalid_url", Message: "Некорректный URL"}
	case errors.Is(err, shortener.ErrAliasTaken):
		return &errorDetail{Code: "alias_taken", Message: "Этот короткий адрес уже занят"}
	case errors.Is(err, shortener.ErrReservedPath):
		return &errorDetail{Code: "reserved_path", Message: "Этот короткий адрес зарезервирован системой"}
	case errors.Is(err, shortener.ErrInvalidAlias):
		return &errorDetail{Code: "invalid_alias", Message: "Некорректный короткий адрес"}
	case errors.Is(err, shortener.ErrInvalidExpires):
		return &errorDetail{Code: "invalid_expires", Message: "Некорректный срок жизни"}
	case errors.Is(err, shortener.ErrInvalidRedirectStatus):
		return &errorDetail{Code: "invalid_redirect_status", Message: "Некорректный код редиректа"}
	case errors.Is(err, shortener.ErrInvalidPassword):
		return &errorDetail{Code: "invalid_password", Message: "Некорректный пароль ссылки"}
	case errors.Is(err, shortener.ErrUnsafeURL):
		return &errorDetail{Code: "unsafe_url", Message: "Ссылка помечена как небезопасная"}
	default:
		return &errorDetail{Code: "internal_error", Message: "Внутренняя ошибка сервера"}
	}
}
