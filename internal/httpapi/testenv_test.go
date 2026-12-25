package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	db "github.com/nexxserve/nexxnotify/internal/db"
	"github.com/nexxserve/nexxnotify/internal/httpapi"
	"github.com/nexxserve/nexxnotify/internal/provider"
	"github.com/nexxserve/nexxnotify/internal/secrets"
)

// testEnv is a running API on a random port backed by the test database.
type testEnv struct {
	pool *pgxpool.Pool
	box  *secrets.Box
	base string // http://127.0.0.1:<port>
}

func uid() string {
	return fmt.Sprintf("_%d", rand.Intn(999999))
}

// testDB connects to DATABASE_URL (default: the docker-compose database). It
// skips when no database answers, unless NEXXNOTIFY_REQUIRE_DB=true (CI).
func testDB(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://nexxnotify:nexxnotify@localhost:5433/nexxnotify?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err == nil {
		err = pool.Ping(ctx)
	}
	if err != nil {
		if os.Getenv("NEXXNOTIFY_REQUIRE_DB") == "true" {
			t.Fatalf("test database at %s: %v", dsn, err)
		}
		t.Skipf("no test database at %s (skipping): %v", dsn, err)
	}
	t.Cleanup(pool.Close)
	if err := db.MigrateUp(dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	q := db.New(pool)
	for _, pid := range []string{"twilio", "infobip", "resend", "smtp", "ses", "fcm"} {
		if _, err := q.SeedProvider(ctx, db.SeedProviderParams{ID: pid, DisplayName: pid}); err != nil {
			t.Fatalf("seed provider %s: %v", pid, err)
		}
	}
	return pool, dsn
}

func testBox(t *testing.T) *secrets.Box {
	t.Helper()
	box, err := secrets.New(bytes.Repeat([]byte{9}, secrets.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func setupTestEnv(t *testing.T) *testEnv {
	t.Helper()
	return setupTestEnvWith(t, nil)
}

// setupTestEnvWith starts the API with no providers configured, after
// configure adjusts its options.
func setupTestEnvWith(t *testing.T, configure func(*httpapi.Options)) *testEnv {
	t.Helper()
	pool, _ := testDB(t)
	opts := httpapi.Options{
		Log:      slog.New(slog.NewJSONHandler(io.Discard, nil)),
		Registry: provider.NewRegistry([]provider.Provider{}, nil),
		Pool:     pool,
		Box:      testBox(t),
		DevMode:  true,
	}
	if configure != nil {
		configure(&opts)
	}
	handler, err := httpapi.NewServer(opts)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			t.Errorf("shutdown: %v", err)
		}
		if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("serve: %v", err)
		}
	})
	return &testEnv{pool: pool, box: opts.Box, base: "http://" + ln.Addr().String()}
}

func doReq(t *testing.T, e *testEnv, method, path string, body any) (int, map[string]any) {
	t.Helper()
	return doReqWith(t, e, method, path, body, nil)
}

// doReqWith sends a JSON request with extra headers and decodes the answer.
func doReqWith(t *testing.T, e *testEnv, method, path string, body any, headers map[string]string) (int, map[string]any) {
	t.Helper()
	var reqBody io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reqBody = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, e.base+path, reqBody)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return send(t, req)
}

func send(t *testing.T, req *http.Request) (int, map[string]any) {
	t.Helper()
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("do request %s %s: %v", req.Method, req.URL.Path, err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			t.Errorf("close body: %v", err)
		}
	}()
	var result map[string]any
	if resp.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			t.Fatalf("decode %s %s response (HTTP %d): %v", req.Method, req.URL.Path, resp.StatusCode, err)
		}
	}
	return resp.StatusCode, result
}
