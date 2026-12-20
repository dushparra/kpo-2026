package adapters

import (
	"net/http"

	"github.com/dushparra/kpo-2026/hw4/internal/platform"
	"github.com/dushparra/kpo-2026/hw4/internal/value"
	"github.com/dushparra/kpo-2026/hw4/services/payments/internal/application"
)

type Handler struct{ service *application.Service }

func Routes(mux *http.ServeMux, service *application.Service) {
	handler := Handler{service}
	mux.HandleFunc("POST /accounts", handler.create)
	mux.HandleFunc("GET /accounts/balance", handler.get)
	mux.HandleFunc("POST /accounts/topups", handler.deposit)
}
func (handler Handler) create(w http.ResponseWriter, r *http.Request) {
	user, err := platform.User(r)
	if err != nil {
		platform.Error(w, r, err)
		return
	}
	view, created, err := handler.service.Create(r.Context(), user)
	if err != nil {
		platform.Error(w, r, err)
		return
	}
	status := 200
	if created {
		status = 201
	}
	platform.JSON(w, status, view)
}
func (handler Handler) get(w http.ResponseWriter, r *http.Request) {
	user, err := platform.User(r)
	if err != nil {
		platform.Error(w, r, err)
		return
	}
	view, err := handler.service.Get(r.Context(), user)
	if err != nil {
		platform.Error(w, r, err)
		return
	}
	platform.JSON(w, 200, view)
}
func (handler Handler) deposit(w http.ResponseWriter, r *http.Request) {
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
		Amount int64 `json:"amount"`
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
	view, _, err := handler.service.Deposit(r.Context(), user, amount, key)
	if err != nil {
		platform.Error(w, r, err)
		return
	}
	platform.JSON(w, 200, view)
}
