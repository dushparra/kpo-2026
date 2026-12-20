package adapters

import (
	"net/http"

	"github.com/dushparra/kpo-2026/hw4/internal/platform"
	"github.com/dushparra/kpo-2026/hw4/internal/value"
	"github.com/dushparra/kpo-2026/hw4/services/orders/internal/application"
)

type Handler struct{ service *application.Service }

func Routes(mux *http.ServeMux, service *application.Service) {
	handler := Handler{service}
	mux.HandleFunc("POST /orders", handler.create)
	mux.HandleFunc("GET /orders", handler.list)
	mux.HandleFunc("GET /orders/{id}", handler.get)
}
func (handler Handler) create(w http.ResponseWriter, r *http.Request) {
	user, err := platform.User(r)
	if err != nil {
		platform.Error(w, r, err)
		return
	}
	key, err := platform.Key(r)
	if err != nil {
		platform.Error(w, r, err)
		return
	}
	var input struct {
		Amount      int64  `json:"amount"`
		Description string `json:"description"`
	}
	if err = platform.ReadJSON(w, r, &input); err != nil {
		platform.Error(w, r, err)
		return
	}
	amount, err := value.NewAmount(input.Amount)
	if err != nil {
		platform.Error(w, r, err)
		return
	}
	order, created, err := handler.service.Create(r.Context(), user, amount, input.Description, key, platform.RequestID(r.Context()))
	if err != nil {
		platform.Error(w, r, err)
		return
	}
	w.Header().Set("Location", "/orders/"+order.ID)
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	platform.JSON(w, status, order)
}
func (handler Handler) list(w http.ResponseWriter, r *http.Request) {
	user, err := platform.User(r)
	if err != nil {
		platform.Error(w, r, err)
		return
	}
	orders, err := handler.service.List(r.Context(), user)
	if err != nil {
		platform.Error(w, r, err)
		return
	}
	platform.JSON(w, 200, orders)
}
func (handler Handler) get(w http.ResponseWriter, r *http.Request) {
	user, err := platform.User(r)
	if err != nil {
		platform.Error(w, r, err)
		return
	}
	id, err := value.ParseID(r.PathValue("id"))
	if err != nil {
		platform.Error(w, r, err)
		return
	}
	order, err := handler.service.Get(r.Context(), user, id)
	if err != nil {
		platform.Error(w, r, err)
		return
	}
	platform.JSON(w, 200, order)
}
