// Command smoke exercises the actual API executable or production image with
// disposable PostgreSQL, the checked-in catalog, and synthetic credentials.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
)

const testSecret = "smoke-test-only-secret-at-least-32-bytes"

type runner struct {
	ctx                  context.Context
	root, temp, image    string
	network, db, apiName string
	dsn, containerDSN    string
	api, importer        string
	client               *http.Client
}

func main() {
	image := flag.String("image", "", "test this existing Docker image instead of a native executable")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *image); err != nil {
		fmt.Fprintln(os.Stderr, "smoke failed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, image string) (err error) {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(root, ".bin", "goose")); err != nil {
		return errors.New("run make tools first, then run smoke from the repository root")
	}
	temp, err := os.MkdirTemp("", "room-smoke-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	id := "room-smoke-" + uuid.NewString()
	r := &runner{ctx: ctx, root: root, temp: temp, image: image, network: id, db: id + "-db", apiName: id + "-api",
		api: filepath.Join(temp, "api"), importer: filepath.Join(temp, "import-rooms"),
		client: &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	defer r.client.CloseIdleConnections()
	defer func() { err = errors.Join(err, r.cleanup(err != nil)) }()
	if _, err := r.command(root, nil, "docker", "info", "--format", "{{.ServerVersion}}"); err != nil {
		return errors.New("Docker is required for disposable smoke databases")
	}
	// Neither the API nor importer inherits local database/OAuth/ADC settings.
	if err := os.WriteFile(filepath.Join(temp, "adc.json"), []byte(`{"type":"authorized_user","client_id":"smoke","client_secret":"smoke","refresh_token":"smoke"}`), 0644); err != nil {
		return err
	}
	catalog, err := os.ReadFile(filepath.Join(root, "rooms.json"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(temp, "rooms.json"), catalog, 0644); err != nil {
		return err
	}
	if image == "" {
		if _, err := r.command(root, nil, "go", "build", "-o", r.api, "./cmd/api"); err != nil {
			return err
		}
	}
	if _, err := r.command(root, nil, "go", "build", "-o", r.importer, "./cmd/import-rooms"); err != nil {
		return err
	}
	if err := r.database(); err != nil {
		return err
	}
	if err := r.importCatalog(catalog); err != nil {
		return err
	}
	if image == "" {
		fmt.Println("Checking startup without PostgreSQL")
		if err := r.checkAPI(false); err != nil {
			return err
		}
	}
	fmt.Println("Checking authenticated API with PostgreSQL")
	if err := r.checkAPI(true); err != nil {
		return err
	}
	if err := r.checkInvalidCatalog(); err != nil {
		return err
	}
	fmt.Println("Smoke checks passed")
	return nil
}

// Commands have independent deadlines; no command text containing credentials is logged.
func (r *runner) command(dir string, env []string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(r.ctx, 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env = dir, env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s failed: %w\n%s", filepath.Base(name), err, out)
	}
	return strings.TrimSpace(string(out)), nil
}

func (r *runner) environment(dsn string) []string {
	return []string{
		"PATH=" + os.Getenv("PATH"), "APP_ENV=production", "DATABASE_URL=" + dsn,
		"JWT_SECRET=" + testSecret, "FRONTEND_URL=https://smoke.example",
		"GOOGLE_SPREADSHEET_ID=smoke", "GOOGLE_SHEET_RANGE=Bookings!A:AM",
		"GOOGLE_APPLICATION_CREDENTIALS=" + filepath.Join(r.temp, "adc.json"),
		"SHUTDOWN_TIMEOUT=3s", "DB_CONNECT_TIMEOUT=3s", "DB_MAX_CONNS=2",
		// Fail any accidental remote HTTP call instead of using developer credentials/network.
		"HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=localhost,127.0.0.1",
	}
}

func (r *runner) cleanup(failed bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if failed {
		for _, name := range []string{r.apiName, r.db} {
			if exec.CommandContext(ctx, "docker", "inspect", name).Run() != nil {
				continue
			}
			out, _ := exec.CommandContext(ctx, "docker", "logs", "--tail", "100", name).CombinedOutput()
			fmt.Fprintf(os.Stderr, "%s logs:\n%s\n", name, out)
		}
	}
	var errs []error
	for _, name := range []string{r.apiName, r.db} {
		// Absent containers are normal when setup failed or a case already cleaned up.
		if exec.CommandContext(ctx, "docker", "inspect", name).Run() == nil {
			if err := exec.CommandContext(ctx, "docker", "rm", "-fv", name).Run(); err != nil {
				errs = append(errs, fmt.Errorf("remove smoke container: %w", err))
			}
		}
	}
	if exec.CommandContext(ctx, "docker", "network", "inspect", r.network).Run() == nil {
		if err := exec.CommandContext(ctx, "docker", "network", "rm", r.network).Run(); err != nil {
			errs = append(errs, fmt.Errorf("remove smoke network: %w", err))
		}
	}
	return errors.Join(errs...)
}

func poll(ctx context.Context, timeout time.Duration, check func() error) error {
	deadline, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var last error
	for {
		if last = check(); last == nil {
			return nil
		}
		select {
		case <-deadline.Done():
			return fmt.Errorf("deadline waiting for condition: %w (%v)", deadline.Err(), last)
		case <-time.After(200 * time.Millisecond):
		}
	}
}
