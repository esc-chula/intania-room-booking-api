package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/infrastructure/token"
	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/repository/postgres"
	"github.com/MadManJJ/room-reservation-api/internal/core/domain/room"
	"github.com/MadManJJ/room-reservation-api/internal/core/domain/user"
)

type application struct {
	r       *runner
	baseURL string
	cmd     *exec.Cmd
	done    chan struct{}
	exitErr error // read only after done closes
	log     *os.File
}

func (r *runner) launch(withDB, invalidCatalog bool) (*application, error) {
	dsn := ""
	if withDB {
		dsn = r.dsn
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		return nil, err
	}
	a := &application{r: r, baseURL: "http://" + address}
	if r.image != "" {
		if withDB {
			dsn = r.containerDSN
		}
		args := []string{"run", "-d", "--name", r.apiName, "--network", r.network, "-p", address + ":8080",
			"--mount", "type=bind,src=" + filepath.Join(r.temp, "adc.json") + ",dst=/tmp/adc.json,readonly"}
		for _, env := range r.environment(dsn) {
			// Exercise the image's own production defaults and executable search path.
			if strings.HasPrefix(env, "APP_ENV=") || strings.HasPrefix(env, "PATH=") {
				continue
			}
			if strings.HasPrefix(env, "GOOGLE_APPLICATION_CREDENTIALS=") {
				env = "GOOGLE_APPLICATION_CREDENTIALS=/tmp/adc.json"
			}
			args = append(args, "-e", env)
		}
		if invalidCatalog {
			args = append(args, "--mount", "type=bind,src="+filepath.Join(r.temp, "invalid.json")+",dst=/app/rooms.json,readonly")
		}
		if _, err := r.command(r.root, nil, "docker", append(args, r.image)...); err != nil {
			return nil, err
		}
		return a, nil
	}
	dir := r.temp
	if invalidCatalog {
		dir = filepath.Join(r.temp, "invalid")
		if err := os.Mkdir(dir, 0755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, "rooms.json"), []byte(`{"ENG 3":["305"]}`), 0644); err != nil {
			return nil, err
		}
	}
	a.log, err = os.Create(filepath.Join(dir, "api.log"))
	if err != nil {
		return nil, err
	}
	a.cmd = exec.CommandContext(r.ctx, r.api)
	a.cmd.Dir, a.cmd.Env = dir, append(r.environment(dsn), "HTTP_ADDR="+address)
	a.cmd.Stdout, a.cmd.Stderr = a.log, a.log
	if err := a.cmd.Start(); err != nil {
		a.log.Close()
		return nil, err
	}
	a.done = make(chan struct{})
	go func() {
		a.exitErr = a.cmd.Wait()
		close(a.done)
	}()
	return a, nil
}

func (a *application) running() bool {
	if a.cmd != nil {
		select {
		case <-a.done:
			return false
		default:
			return true
		}
	}
	state, err := a.r.command(a.r.root, nil, "docker", "inspect", "--format", "{{.State.Running}}", a.r.apiName)
	return err == nil && state == "true"
}

func (a *application) waitReady() error {
	ctx, cancel := context.WithTimeout(a.r.ctx, 30*time.Second)
	defer cancel()
	var last error
	for {
		if !a.running() {
			return errors.New("API exited before readiness")
		}
		if last = a.probe("/ready", 200, "ready"); last == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("API startup deadline: %w (%v)", ctx.Err(), last)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (a *application) stop() error {
	if !a.running() {
		return errors.New("API exited before graceful shutdown check")
	}
	if a.cmd == nil {
		if _, err := a.r.command(a.r.root, nil, "docker", "stop", "--time", "8", a.r.apiName); err != nil {
			return err
		}
		code, err := a.r.command(a.r.root, nil, "docker", "inspect", "--format", "{{.State.ExitCode}}", a.r.apiName)
		if err != nil || code != "0" {
			return fmt.Errorf("container did not shut down cleanly (exit %s): %v", code, err)
		}
		return nil
	}
	if err := a.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		return err
	}
	select {
	case <-a.done:
		return a.exitErr
	case <-time.After(8 * time.Second):
		return errors.New("API exceeded graceful shutdown deadline")
	}
}

func (a *application) cleanup(failed bool) {
	if a.cmd == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if failed {
			out, _ := exec.CommandContext(ctx, "docker", "logs", a.r.apiName).CombinedOutput()
			fmt.Fprintf(os.Stderr, "API container logs:\n%s\n", out)
		}
		// The runner's final cleanup also retries removal and reports failures.
		_ = exec.CommandContext(ctx, "docker", "rm", "-fv", a.r.apiName).Run()
		return
	}
	if a.running() {
		_ = a.cmd.Process.Kill()
		<-a.done
	}
	_ = a.log.Close()
	if failed {
		out, _ := os.ReadFile(a.log.Name())
		fmt.Fprintf(os.Stderr, "API logs:\n%s\n", out)
	}
}

func (a *application) request(path string, status int, cookie string, cache bool, target any) error {
	req, err := http.NewRequestWithContext(a.r.ctx, http.MethodGet, a.baseURL+path, nil)
	if err != nil {
		return err
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "room_auth", Value: cookie})
	}
	response, err := a.r.client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != status {
		return fmt.Errorf("%s returned %d, want %d", path, response.StatusCode, status)
	}
	if cache && response.Header.Get("Cache-Control") != "no-store" {
		return fmt.Errorf("%s missing Cache-Control: no-store", path)
	}
	if target != nil {
		decoder := json.NewDecoder(io.LimitReader(response.Body, 1<<20))
		if err := decoder.Decode(target); err != nil {
			return fmt.Errorf("%s invalid JSON: %w", path, err)
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return fmt.Errorf("%s has trailing response data", path)
		}
	}
	return nil
}

func (a *application) probe(path string, status int, value string) error {
	var body map[string]any
	if err := a.request(path, status, "", true, &body); err != nil {
		return err
	}
	if len(body) != 1 || body["status"] != value {
		return fmt.Errorf("%s unexpected probe payload", path)
	}
	return nil
}

func (r *runner) checkAPI(withDB bool) (err error) {
	a, err := r.launch(withDB, false)
	if err != nil {
		return err
	}
	defer func() { a.cleanup(err != nil) }()
	if err := a.waitReady(); err != nil {
		return err
	}
	if err := a.probe("/health", 200, "ok"); err != nil {
		return err
	}
	if err := a.request("/swagger/doc.json", 404, "", false, nil); err != nil {
		return err
	}
	status := 503
	if withDB {
		status = 401
	}
	for _, path := range []string{"/api/v1/auth/me", "/api/v1/rooms", "/api/v1/admin/sheet-bookings", "/api/v1/admin/sheet-bookings/calendar", "/api/v1/admin/sheet-bookings/weekly"} {
		for _, cookie := range []string{"", "invalid-cookie"} {
			if err := a.request(path, status, cookie, true, nil); err != nil {
				return err
			}
		}
	}
	if withDB {
		if err := r.authenticated(a); err != nil {
			return err
		}
		fmt.Println("Checking PostgreSQL outage and recovery")
		if _, err := r.command(r.root, nil, "docker", "stop", "--time", "5", r.db); err != nil {
			return err
		}
		if err := a.probe("/health", 200, "ok"); err != nil {
			return err
		}
		if err := a.probe("/ready", 503, "unavailable"); err != nil {
			return err
		}
		if _, err := r.command(r.root, nil, "docker", "start", r.db); err != nil {
			return err
		}
		if err := r.waitDatabase(); err != nil {
			return err
		}
		if err := a.waitReady(); err != nil {
			return err
		}
	}
	return a.stop()
}

func (r *runner) authenticated(a *application) error {
	zone := time.FixedZone("Asia/Bangkok", 7*60*60)
	now := time.Now().In(zone)
	day := time.Date(now.Year(), now.Month(), now.Day()+15, 0, 0, 0, 0, zone)
	bookedID, err := r.seedBooking(day)
	if err != nil {
		return err
	}
	tokens, err := token.New(testSecret)
	if err != nil {
		return err
	}
	cookie, err := tokens.Issue(smokeUserID)
	if err != nil {
		return err
	}
	var profile user.User
	if err := a.request("/api/v1/auth/me", 200, cookie, true, &profile); err != nil {
		return err
	}
	if profile.ID != smokeUserID || profile.FirstName != "Smoke" || profile.Role != user.RoleUserB || profile.Email != "smoke@example.invalid" {
		return errors.New("authenticated profile does not match seeded user")
	}
	data, err := os.ReadFile(filepath.Join(r.root, "rooms.json"))
	if err != nil {
		return err
	}
	var catalog map[string][]postgres.RoomSeed
	if err := json.Unmarshal(data, &catalog); err != nil {
		return err
	}
	want := map[string]bool{}
	for building, entries := range catalog {
		for _, entry := range entries {
			if _, ok := entry.Access[user.RoleUserB]; ok {
				want[strings.TrimSpace(building)+"\x00"+strings.TrimSpace(entry.Name)] = true
			}
		}
	}
	var result room.Result
	if err := a.request("/api/v1/rooms", 200, cookie, true, &result); err != nil {
		return err
	}
	if len(result.Items) != len(want) || len(want) == 0 || result.EarliestBookingDate != now.Format(time.DateOnly) {
		return errors.New("room response has incorrect catalog size or earliest date")
	}
	for _, item := range result.Items {
		key := item.Building.Name + "\x00" + item.Name
		if !want[key] || item.ID == "" || item.Building.ID == "" || item.Availability != nil {
			return errors.New("room response does not match imported catalog")
		}
		delete(want, key)
	}
	values := url.Values{"start_at": {day.Add(10 * time.Hour).Format(time.RFC3339)}, "end_at": {day.Add(11 * time.Hour).Format(time.RFC3339)}}
	if err := a.request("/api/v1/rooms?"+values.Encode(), 200, cookie, true, &result); err != nil {
		return err
	}
	found := false
	for _, item := range result.Items {
		if item.Availability == nil || item.Availability.Date != day.Format(time.DateOnly) || item.Availability.Intervals == nil {
			return errors.New("room response has invalid availability")
		}
		if item.ID == bookedID {
			v := item.Availability
			if v.Status != room.StatusBooked || len(v.Intervals) != 1 || v.Intervals[0].Status != "APPROVED" ||
				!v.Intervals[0].StartAt.Equal(day.Add(10*time.Hour)) || v.OpensAt == nil || !v.OpensAt.Equal(day.Add(9*time.Hour)) {
				return errors.New("room response lost approved booking or opening override")
			}
			found = true
		}
	}
	if !found {
		return errors.New("booked room missing from availability response")
	}
	return nil
}

func (r *runner) checkInvalidCatalog() (err error) {
	fmt.Println("Checking malformed catalog causes startup failure")
	if err := os.WriteFile(filepath.Join(r.temp, "invalid.json"), []byte(`{"ENG 3":["305"]}`), 0644); err != nil {
		return err
	}
	a, err := r.launch(false, true)
	if err != nil {
		return err
	}
	defer func() { a.cleanup(err != nil) }()
	if err := a.waitReady(); err == nil {
		return errors.New("malformed catalog passed readiness")
	}
	if a.running() {
		return errors.New("API did not exit after malformed catalog")
	}
	var logs string
	if a.cmd == nil {
		code, err := r.command(r.root, nil, "docker", "inspect", "--format", "{{.State.ExitCode}}", r.apiName)
		if err != nil || code == "0" {
			return errors.New("malformed catalog did not cause nonzero container exit")
		}
		logs, err = r.command(r.root, nil, "docker", "logs", r.apiName)
		if err != nil {
			return err
		}
	} else {
		if a.exitErr == nil {
			return errors.New("malformed catalog did not cause nonzero process exit")
		}
		data, err := os.ReadFile(a.log.Name())
		if err != nil {
			return err
		}
		logs = string(data)
	}
	if !strings.Contains(logs, "decode rooms.json") {
		return errors.New("negative startup check failed for a reason other than catalog decoding")
	}
	return nil
}
