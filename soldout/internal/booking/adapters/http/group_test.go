package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/nikolaysavelev/soldout/internal/booking/api"
	catalogapi "github.com/nikolaysavelev/soldout/internal/catalog/api"
)

type groupService struct {
	api.Service
	input api.CreateGroupInput
	err   error
}

func (s *groupService) CreateGroup(_ context.Context, in api.CreateGroupInput) (api.HoldGroup, error) {
	s.input = in
	return api.HoldGroup{}, s.err
}

func TestGroupHTTPContract(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
	}{
		{"создание", nil, http.StatusCreated},
		{"конфликт", api.ErrSeatHeld, http.StatusConflict},
		{"ключ занят", api.ErrIdempotencyConflict, http.StatusConflict},
		{"допуск", api.ErrAdmissionRequired, http.StatusUnauthorized},
		{"неверный сектор", catalogapi.ErrValidation, http.StatusUnprocessableEntity},
		{"нет сектора", catalogapi.ErrSectorNotFound, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &groupService{err: tc.err}
			router := chi.NewRouter()
			New(svc).Mount(router)
			req := httptest.NewRequest(http.MethodPost, "/v1/holds/group", strings.NewReader(`{"count":2}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", "key")
			req.Header.Set("X-Admission-Token", "token")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if svc.input.IdempotencyKey != "key" || svc.input.AdmissionToken != "token" || svc.input.Count != 2 {
				t.Fatalf("потеряны параметры: %+v", svc.input)
			}
		})
	}
}
