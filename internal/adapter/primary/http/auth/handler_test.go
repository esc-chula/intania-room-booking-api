package auth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	domainauth "github.com/MadManJJ/room-reservation-api/internal/core/domain/auth"
	"github.com/MadManJJ/room-reservation-api/internal/core/domain/user"
)

type stubService struct {
	user        user.User
	token       string
	result      domainauth.Result
	authErr     error
	signInCalls int
}

func (s *stubService) SignInGoogle(context.Context, domainauth.GoogleIdentity) (domainauth.Result, error) {
	s.signInCalls++
	return s.result, nil
}

func (s *stubService) Authenticate(_ context.Context, token string) (user.User, error) {
	s.token = token
	return s.user, s.authErr
}

func TestAuthenticateFailsClosedWhenServiceIsUnavailable(t *testing.T) {
	service := &stubService{authErr: errors.New("database unavailable")}
	handler := New(service, slog.New(slog.NewJSONHandler(io.Discard, nil)), false, http.SameSiteLaxMode)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/admin/sheet-bookings", nil)
	request.AddCookie(&http.Cookie{Name: authCookieName, Value: "signed-token"})
	response := httptest.NewRecorder()
	handler.Authenticate(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("unavailable authentication reached handler")
	})).ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable || response.Body.String() != "{\"error\":\"authentication unavailable\"}\n" {
		t.Fatalf("status=%d body=%q", response.Code, response.Body.String())
	}
}

func TestMeResponse(t *testing.T) {
	for _, tc := range []struct {
		name string
		user user.User
		want string
	}{
		{
			name: "full profile",
			user: user.User{ID: "user-id", FirstName: "Narin", LastName: "Sukjai", Email: "narin@example.com", Title: "นาย", Phone: "0812345678", StudentID: "6500000021", Role: user.RoleUserB, Active: true},
			want: `{"id":"user-id","first_name":"Narin","last_name":"Sukjai","email":"narin@example.com","title":"นาย","phone":"0812345678","role":"USER_B"}`,
		},
		{
			name: "sparse profile omits blank fields",
			user: user.User{ID: "user-id", Email: "narin@example.com", Role: user.RoleUserA, Active: true},
			want: `{"id":"user-id","email":"narin@example.com","role":"USER_A"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := New(&stubService{user: tc.user}, slog.New(slog.NewJSONHandler(io.Discard, nil)), false, http.SameSiteLaxMode)
			request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
			request.AddCookie(&http.Cookie{Name: authCookieName, Value: "signed-token"})
			response := httptest.NewRecorder()
			handler.Authenticate(http.HandlerFunc(handler.Me)).ServeHTTP(response, request)
			if response.Code != http.StatusOK || response.Body.String() != tc.want+"\n" {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
		})
	}
}

func TestHandlerAcceptsServicePort(t *testing.T) {
	service := &stubService{user: user.User{ID: "user-id"}}
	handler := New(service, slog.New(slog.NewJSONHandler(io.Discard, nil)), false, http.SameSiteLaxMode)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	request.AddCookie(&http.Cookie{Name: authCookieName, Value: "signed-token"})
	response := httptest.NewRecorder()
	handler.Authenticate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := CurrentUser(r.Context())
		if !ok || u.ID != "user-id" {
			t.Errorf("authenticated user = %+v, present = %v", u, ok)
		}
		w.WriteHeader(http.StatusNoContent)
	})).ServeHTTP(response, request)
	if response.Code != http.StatusNoContent || service.token != "signed-token" {
		t.Fatalf("status=%d token=%q", response.Code, service.token)
	}
}
