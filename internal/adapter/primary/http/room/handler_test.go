package room

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	httpauth "github.com/MadManJJ/room-reservation-api/internal/adapter/primary/http/auth"
	"github.com/MadManJJ/room-reservation-api/internal/core/domain/auth"
	domainroom "github.com/MadManJJ/room-reservation-api/internal/core/domain/room"
	"github.com/MadManJJ/room-reservation-api/internal/core/domain/user"
)

type stubAuth struct{}

func (stubAuth) SignInGoogle(context.Context, auth.GoogleIdentity) (auth.Result, error) {
	return auth.Result{}, nil
}

func (stubAuth) Authenticate(_ context.Context, token string) (user.User, error) {
	if token != "valid" {
		return user.User{}, auth.ErrUnauthorized
	}
	return user.User{ID: "user-id", Role: user.RoleUserB, Active: true}, nil
}

type stubRooms struct {
	called bool
	role   string
	query  domainroom.Query
	result domainroom.Result
	err    error
}

func (s *stubRooms) Search(_ context.Context, role string, query domainroom.Query) (domainroom.Result, error) {
	s.called, s.role, s.query = true, role, query
	return s.result, s.err
}

func search(service *stubRooms, rawQuery, token string) *httptest.ResponseRecorder {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	authenticate := httpauth.New(stubAuth{}, logger, false, http.SameSiteLaxMode).Authenticate
	request := httptest.NewRequest(http.MethodGet, "/api/v1/rooms", nil)
	request.URL.RawQuery = rawQuery
	if token != "" {
		request.AddCookie(&http.Cookie{Name: "room_auth", Value: token})
	}
	response := httptest.NewRecorder()
	authenticate(http.HandlerFunc(New(service, logger).Search)).ServeHTTP(response, request)
	return response
}

func TestSearchParsesFilters(t *testing.T) {
	service := &stubRooms{result: domainroom.Result{EarliestBookingDate: "2027-01-15", Items: []domainroom.Room{{ID: "room", Name: "305", Equipment: []string{}, Rules: []string{}}}}}
	w := search(service, "start_at=2027-01-15T18:00:00%2B07:00&end_at=2027-01-15T20:00:00%2B07:00&building_id=94F29018-28d8-48a3-96d7-b2a4961cfcec&min_capacity=30&equipment=Projector&equipment=%20Microphone%20&q=305&location_type=classroom", "valid")
	const body = `{"earliest_booking_date":"2027-01-15","items":[{"id":"room","code":null,"name":"305","building":{"id":"","name":""},"location_type":null,"capacity":null,"equipment":[],"description":null,"rules":[],"availability":null}]}` + "\n"
	if w.Code != http.StatusOK || w.Body.String() != body || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("response: %d %v %s", w.Code, w.Header(), w.Body.String())
	}
	start := time.Date(2027, 1, 15, 11, 0, 0, 0, time.UTC)
	if service.role != user.RoleUserB || service.query.Range == nil || !service.query.Range.Start.Equal(start) || !service.query.Range.End.Equal(start.Add(2*time.Hour)) {
		t.Fatalf("role=%s range=%+v", service.role, service.query.Range)
	}
	want := domainroom.Filter{BuildingID: "94f29018-28d8-48a3-96d7-b2a4961cfcec", MinCapacity: 30, Equipment: []string{"Projector", "Microphone"}, Search: "305", LocationType: "classroom"}
	if !reflect.DeepEqual(service.query.Filter, want) {
		t.Fatalf("filter = %+v, want %+v", service.query.Filter, want)
	}
	for _, query := range []string{"", "q="} {
		service := &stubRooms{}
		if w := search(service, query, "valid"); w.Code != http.StatusOK || !reflect.DeepEqual(service.query, domainroom.Query{}) {
			t.Fatalf("%q: %d %+v", query, w.Code, service.query)
		}
	}
}

func TestSearchRejectsInvalidFilters(t *testing.T) {
	for _, query := range []string{
		"start_at=2027-01-15T18:00:00%2B07:00",
		"end_at=2027-01-15T18:00:00%2B07:00",
		"start_at=2027-01-15T18:00:00+07:00&end_at=2027-01-15T20:00:00+07:00",
		"start_at=2027-01-15&end_at=2027-01-15",
		"start_at=&end_at=",
		"building_id=ENG3", "building_id=",
		"min_capacity=0", "min_capacity=-1", "min_capacity=many", "min_capacity=2147483648", "min_capacity=30&min_capacity=40",
		"equipment=", "equipment=Projector&equipment=%20", "location_type=",
		"q=%00", "q=%ff", "q=%zz",
	} {
		service := &stubRooms{}
		if w := search(service, query, "valid"); w.Code != http.StatusBadRequest || service.called || w.Body.String() != "{\"error\":\"invalid query parameters\"}\n" {
			t.Errorf("%q: %d called=%v %s", query, w.Code, service.called, w.Body.String())
		}
	}
}

func TestSearchErrors(t *testing.T) {
	for _, tc := range []struct {
		name, token string
		err         error
		want        int
		body        string
	}{
		{"missing cookie", "", nil, http.StatusUnauthorized, `{"error":"invalid authentication cookie"}`},
		{"invalid cookie", "bad", nil, http.StatusUnauthorized, `{"error":"invalid authentication cookie"}`},
		{"invalid range", "valid", domainroom.ErrInvalidRange, http.StatusBadRequest, `{"error":"invalid query parameters"}`},
		{"database failure", "valid", errors.New("secret database detail"), http.StatusServiceUnavailable, `{"error":"room data unavailable"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &stubRooms{err: tc.err}
			w := search(service, "", tc.token)
			if w.Code != tc.want || w.Body.String() != tc.body+"\n" || w.Header().Get("Cache-Control") != "no-store" || service.called != (tc.token == "valid") {
				t.Fatalf("response: %d called=%v %s", w.Code, service.called, w.Body.String())
			}
		})
	}
}
