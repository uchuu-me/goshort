package admin

import "net/http"

type helpData struct {
	baseData
}

func (h *Handler) helpPage(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, "help", helpData{baseData: h.base(r, "Справка", "admin-help")})
}
