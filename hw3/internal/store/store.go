package store

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/http"

	"github.com/dushparra/kpo-2026/hw3/internal/bootstrap"
	"github.com/dushparra/kpo-2026/hw3/internal/disk"
	"github.com/dushparra/kpo-2026/hw3/internal/httpx"
	"github.com/dushparra/kpo-2026/hw3/internal/protocol"
)

type handler struct{ files disk.Directory }

func New(dataDir string) (http.Handler, error) {
	return bootstrap.Handler(
		func() (disk.Directory, error) { return disk.Open(dataDir) },
		newHandler,
	)
}

func newHandler(files disk.Directory) http.Handler {
	h := handler{files}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.Health)
	mux.HandleFunc("PUT /artifacts/{id}", h.put)
	mux.HandleFunc("GET /artifacts/{id}", h.get)
	return httpx.WithRequestLog(mux)
}

func artifactName(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, err := protocol.ParseSubmissionID(r.PathValue("id"))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_artifact_id", "Некорректный идентификатор артефакта", "")
		return "", false
	}
	return id.String() + ".bin", true
}

func (h handler) put(w http.ResponseWriter, r *http.Request) {
	name, ok := artifactName(w, r)
	if !ok {
		return
	}
	payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, protocol.MaxArtifactBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		httpx.WriteProblem(w, r, http.StatusRequestEntityTooLarge, "artifact_too_large", "Артефакт превышает 8 МиБ", "")
		return
	}
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_artifact", "Не удалось прочитать артефакт", "")
		return
	}
	created, err := h.files.Create(name, payload)
	if err != nil {
		httpx.InternalError(w, r, err)
		return
	}
	if created {
		w.WriteHeader(http.StatusCreated)
		return
	}
	// Повторная загрузка допустима, если содержимое уже сохранённого файла совпадает.
	existing, err := h.files.Read(name)
	if err != nil {
		httpx.InternalError(w, r, err)
		return
	}
	if !bytes.Equal(existing, payload) {
		httpx.WriteProblem(w, r, http.StatusConflict, "artifact_conflict", "Артефакт с таким идентификатором уже существует", "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) get(w http.ResponseWriter, r *http.Request) {
	name, ok := artifactName(w, r)
	if !ok {
		return
	}
	payload, err := h.files.Read(name)
	if errors.Is(err, fs.ErrNotExist) {
		httpx.WriteProblem(w, r, http.StatusNotFound, "artifact_not_found", "Артефакт не найден", "")
		return
	}
	if err != nil {
		httpx.InternalError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(payload)
}
