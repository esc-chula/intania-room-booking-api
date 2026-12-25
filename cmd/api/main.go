package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	_ "github.com/MadManJJ/room-reservation-api/docs"
	httpadapter "github.com/MadManJJ/room-reservation-api/internal/adapter/primary/http"
	httpauth "github.com/MadManJJ/room-reservation-api/internal/adapter/primary/http/auth"
	"github.com/MadManJJ/room-reservation-api/internal/adapter/primary/http/health"
	httproom "github.com/MadManJJ/room-reservation-api/internal/adapter/primary/http/room"
	httpsheetbooking "github.com/MadManJJ/room-reservation-api/internal/adapter/primary/http/sheetbooking"
	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/infrastructure/database"
	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/infrastructure/googlesheets"
	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/infrastructure/token"
	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/repository/postgres"
	"github.com/MadManJJ/room-reservation-api/internal/config"
	"github.com/MadManJJ/room-reservation-api/internal/core/domain/auth"
	"github.com/MadManJJ/room-reservation-api/internal/core/domain/room"
	"github.com/MadManJJ/room-reservation-api/internal/core/domain/sheetbooking"
	"github.com/jackc/pgx/v5/pgxpool"
)

// @title Chula Room Booking API
// @version 0.1.0
// @description Authenticated users can read live spreadsheet bookings. Google OAuth sign-in sets a one-hour HttpOnly authentication cookie.
// @BasePath /
// @securityDefinitions.apikey CookieAuth
// @in header
// @name Cookie
func main() {
	if err := run(); err != nil {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("application stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	c, err := config.Load()
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: c.LogLevel}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var pool *pgxpool.Pool
	if c.DatabaseURL == "" {
		logger.Info("PostgreSQL disabled; DATABASE_URL is not configured")
	} else {
		pool, err = database.Open(ctx, c)
		if err != nil {
			return err
		}
		defer pool.Close()
	}
	var pinger health.Pinger
	if pool != nil {
		pinger = pool
	}
	healthHandler := health.New(pinger, logger)
	var authHandler *httpauth.Handler
	var googleAuth *httpauth.GoogleHandler
	var roomHandler *httproom.Handler
	if c.AuthEnabled {
		tokens, err := token.New(c.JWTSecret)
		if err != nil {
			return err
		}
		authService := auth.New(postgres.NewUsers(pool), tokens, c.GoogleAllowedDomain, c.GoogleAllowedSuffix)
		authHandler = httpauth.New(authService, logger, strings.HasPrefix(c.GoogleRedirectURL, "https://"), c.AuthCookieSameSite)
		roomHandler = httproom.New(room.New(postgres.NewRooms(pool)), logger)
		if c.GoogleClientID != "" {
			googleAuth, err = httpauth.NewGoogle(ctx, authService, postgres.NewOAuthStates(pool), logger, c.GoogleClientID, c.GoogleClientSecret, c.GoogleRedirectURL, c.FrontendURL, c.GoogleAllowedDomain, c.AuthCookieSameSite)
			if err != nil {
				return err
			}
		} else {
			logger.Info("Google OAuth disabled; credentials are not configured")
		}
	} else {
		logger.Info("Authentication disabled; PostgreSQL and JWT_SECRET are required")
		logger.Info("Google OAuth disabled; credentials are not configured")
	}
	mapping, err := os.ReadFile("rooms.json")
	if err != nil {
		return err
	}
	rooms, err := roomNames(mapping)
	if err != nil {
		return fmt.Errorf("decode rooms.json: %w", err)
	}
	sheetReader, err := googlesheets.New(ctx, c.SpreadsheetID, c.SheetRange)
	if err != nil {
		return err
	}
	router := httpadapter.NewRouter(httpadapter.RouterConfig{
		Auth:              authHandler,
		GoogleAuth:        googleAuth,
		Health:            healthHandler,
		Rooms:             roomHandler,
		SheetBookings:     httpsheetbooking.New(sheetbooking.New(sheetReader, rooms), logger),
		Logger:            logger,
		AppEnv:            c.AppEnv,
		FrontendURL:       c.FrontendURL,
		GoogleRedirectURL: c.GoogleRedirectURL,
	})
	server := &http.Server{
		Addr:              c.HTTPAddr,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	served := make(chan error, 1)
	go func() { served <- server.ListenAndServe() }()
	logger.Info("HTTP server starting", "address", c.HTTPAddr, "environment", c.AppEnv)
	select {
	case err := <-served:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		stop()
		logger.Info("HTTP server shutting down")
		shutdown, cancel := context.WithTimeout(context.Background(), c.ShutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
		if err := <-served; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		logger.Info("HTTP server stopped")
		return nil
	}
}

// roomNames keeps only the room names per building, which the Sheets endpoints need.
func roomNames(data []byte) (map[string][]string, error) {
	var catalog map[string][]struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		return nil, err
	}
	rooms := make(map[string][]string, len(catalog))
	for building, entries := range catalog {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name)
		}
		rooms[building] = names
	}
	return rooms, nil
}
