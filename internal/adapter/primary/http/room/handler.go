package room

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	httpauth "github.com/MadManJJ/room-reservation-api/internal/adapter/primary/http/auth"
	domainroom "github.com/MadManJJ/room-reservation-api/internal/core/domain/room"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
)

type Handler struct {
	service domainroom.Service
	logger  *slog.Logger
}

type errorResponse struct {
	Error string `json:"error"`
}

var errInvalidQuery = errors.New("invalid query parameters")

func New(service domainroom.Service, logger *slog.Logger) *Handler {
	return &Handler{service: service, logger: logger}
}

// Search returns the rooms that the current user may request.
// @Summary Search rooms
// @Description Returns every matching room in the caller's catalog, including booked and unavailable rooms. USER_A and USER_B see their own catalogs; OS and ADMIN preview the USER_B catalog. Send start_at and end_at together to get availability; without them availability is null. Status is AVAILABLE, BOOKED, or UNAVAILABLE. USER_A requires 14 days advance notice; USER_B, OS, and ADMIN may search availability from today. earliest_booking_date reflects this role policy in Bangkok time. Intervals include dated bookings and open-ended weekly bookings that match the Bangkok date. Pending requests appear in intervals but do not block a room. capacity, description, opens_at, closes_at, and reason may be null.
// @Tags rooms
// @Produce json
// @Security CookieAuth
// @Param start_at query string false "RFC 3339 start time; requires end_at and the same Bangkok date" example(2027-01-15T10:00:00+07:00)
// @Param end_at query string false "RFC 3339 end time; requires start_at and must be later" example(2027-01-15T12:00:00+07:00)
// @Param building_id query string false "Building UUID"
// @Param min_capacity query int false "Minimum capacity; excludes rooms without a known capacity"
// @Param equipment query []string false "Required equipment label; repeat for more items" collectionFormat(multi)
// @Param q query string false "Case-insensitive substring search in room or building name"
// @Success 200 {object} domainroom.Result
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 503 {object} errorResponse
// @Router /api/v1/rooms [get]
func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	u, ok := httpauth.CurrentUser(r.Context())
	if !ok {
		respond(w, http.StatusUnauthorized, errorResponse{Error: "invalid authentication cookie"})
		return
	}
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		respond(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	result, err := h.service.Search(ctx, u.Role, query)
	if errors.Is(err, domainroom.ErrInvalidRange) {
		respond(w, http.StatusBadRequest, errorResponse{Error: errInvalidQuery.Error()})
		return
	}
	if err != nil {
		h.logger.ErrorContext(r.Context(), "room search failed", "error_type", fmt.Sprintf("%T", err), "request_id", chimiddleware.GetReqID(r.Context()))
		respond(w, http.StatusServiceUnavailable, errorResponse{Error: "room data unavailable"})
		return
	}
	respond(w, http.StatusOK, result)
}

func parseQuery(raw string) (domainroom.Query, error) {
	var query domainroom.Query
	values, err := url.ParseQuery(raw)
	if err != nil {
		return query, errInvalidQuery
	}
	for _, name := range []string{"start_at", "end_at", "building_id", "min_capacity", "equipment", "q"} {
		for i, value := range values[name] {
			value = strings.TrimSpace(value)
			// PostgreSQL text cannot hold NUL or invalid UTF-8. A blank q matches every room.
			if !utf8.ValidString(value) || strings.ContainsRune(value, 0) || value == "" && name != "q" || i > 0 && name != "equipment" {
				return query, errInvalidQuery
			}
			values[name][i] = value
		}
	}
	if values.Has("start_at") != values.Has("end_at") {
		return query, errInvalidQuery
	}
	if values.Has("start_at") {
		start, startErr := time.Parse(time.RFC3339, values.Get("start_at"))
		end, endErr := time.Parse(time.RFC3339, values.Get("end_at"))
		if startErr != nil || endErr != nil {
			return query, errInvalidQuery
		}
		query.Range = &domainroom.TimeRange{Start: start, End: end}
	}
	if values.Has("building_id") {
		id, err := uuid.Parse(values.Get("building_id"))
		if err != nil {
			return query, errInvalidQuery
		}
		query.BuildingID = id.String()
	}
	if values.Has("min_capacity") {
		capacity, err := strconv.ParseInt(values.Get("min_capacity"), 10, 32)
		if err != nil || capacity < 1 {
			return query, errInvalidQuery
		}
		query.MinCapacity = int(capacity)
	}
	query.Equipment = values["equipment"]
	query.Search = values.Get("q")
	return query, nil
}

func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
