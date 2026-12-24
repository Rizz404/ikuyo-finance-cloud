package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/labstack/echo/v5"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/auth"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/authtest"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/pgtest"
)

var testDB *pgxpool.Pool

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	dsn, stop, err := pgtest.Start()
	if err != nil {
		log.Print(err)
		return 1
	}
	defer func() {
		if err := stop(); err != nil {
			log.Print(err)
		}
	}()

	ctx := context.Background()
	migrator, sqlDB, err := pgtest.Migrator(dsn)
	if err != nil {
		log.Print(err)
		return 1
	}
	_, err = migrator.Up(ctx)
	if err := errors.Join(err, sqlDB.Close()); err != nil {
		log.Print(err)
		return 1
	}

	testDB, err = pgxpool.New(ctx, dsn)
	if err != nil {
		log.Print(err)
		return 1
	}
	defer testDB.Close()
	return m.Run()
}

type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type fixture struct {
	t       *testing.T
	project *authtest.Project
	handler http.Handler
	logs    *logBuffer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	project := authtest.New()
	t.Cleanup(project.Close)
	project.AddKey("k1")
	logs := &logBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	return &fixture{t: t, project: project, logs: logs,
		handler: New(testDB, auth.NewVerifier(project.Issuer, logger), logger)}
}

func (f *fixture) token(id uuid.UUID) string {
	return f.project.Token("k1", f.project.Claims(id.String()))
}

func (f *fixture) do(method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res := httptest.NewRecorder()
	f.handler.ServeHTTP(res, req)
	return res
}

func (f *fixture) me(res *httptest.ResponseRecorder) api.Me {
	f.t.Helper()
	if res.Code != http.StatusOK {
		f.t.Fatalf("status %d: %s", res.Code, res.Body)
	}
	var me api.Me
	if err := json.Unmarshal(res.Body.Bytes(), &me); err != nil {
		f.t.Fatal(err)
	}
	return me
}

func (f *fixture) problem(res *httptest.ResponseRecorder, status int, code api.ProblemCode) {
	f.t.Helper()
	var p api.Problem
	if err := json.Unmarshal(res.Body.Bytes(), &p); err != nil {
		f.t.Fatalf("bukan JSON: %d %s", res.Code, res.Body)
	}
	if res.Code != status || p.Status != status || p.Code != code || p.Type != "about:blank" || p.Title == "" {
		f.t.Fatalf("status %d body %s, mau %d %s", res.Code, res.Body, status, code)
	}
	if ct := res.Header().Get("Content-Type"); ct != "application/problem+json" {
		f.t.Fatalf("Content-Type = %q", ct)
	}
}

func userRows(t *testing.T, id uuid.UUID) int {
	t.Helper()
	var n int
	if err := testDB.QueryRow(context.Background(), "SELECT count(*) FROM users WHERE id = $1", id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestHealth(t *testing.T) {
	f := newFixture(t)
	res := f.do("GET", "/healthz", "", "")
	if res.Code != http.StatusOK || strings.TrimSpace(res.Body.String()) != `{"status":"ok"}` {
		t.Fatalf("%d %s", res.Code, res.Body)
	}
}

func TestDatabaseDown(t *testing.T) {
	// Port 1 di localhost tidak ada yang mendengarkan.
	db, err := pgxpool.New(context.Background(), "postgres://u:p@127.0.0.1:1/db?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	f := newFixture(t)
	logger := slog.New(slog.NewJSONHandler(f.logs, nil))
	f.handler = New(db, auth.NewVerifier(f.project.Issuer, logger), logger)

	f.problem(f.do("GET", "/healthz", "", ""), http.StatusServiceUnavailable, api.Unavailable)
	f.problem(f.do("GET", "/v1/me", f.token(uuid.New()), ""), http.StatusServiceUnavailable, api.Unavailable)
}

func TestTimeout(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	req := httptest.NewRequest("GET", "/v1/me", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+f.token(uuid.New()))
	res := httptest.NewRecorder()
	f.handler.ServeHTTP(res, req)
	f.problem(res, http.StatusServiceUnavailable, api.Unavailable)
}

func TestFirstRequestCreatesUser(t *testing.T) {
	f := newFixture(t)
	id := uuid.New()

	me := f.me(f.do("GET", "/v1/me", f.token(id), ""))
	want := api.Me{Id: id, MainCurrency: api.CurrencyCodeIDR, TransactionLimit: 50_000}
	if me != want {
		t.Fatalf("me = %+v", me)
	}
	if n := userRows(t, id); n != 1 {
		t.Fatalf("baris = %d", n)
	}
}

func TestConcurrentFirstRequests(t *testing.T) {
	f := newFixture(t)
	for range 5 {
		id := uuid.New()
		token := f.token(id)
		start := make(chan struct{})
		codes := make(chan int, 16)
		var wg sync.WaitGroup
		for i := range 16 {
			wg.Go(func() {
				<-start
				if i%2 == 0 {
					codes <- f.do("GET", "/v1/me", token, "").Code
				} else {
					codes <- f.do("PATCH", "/v1/me", token, `{"main_currency":"USD"}`).Code
				}
			})
		}
		close(start)
		wg.Wait()
		close(codes)
		for code := range codes {
			if code != http.StatusOK {
				t.Fatalf("status %d; log: %s", code, f.logs)
			}
		}
		if n := userRows(t, id); n != 1 {
			t.Fatalf("baris = %d", n)
		}
	}
}

func TestUsersAreIsolated(t *testing.T) {
	f := newFixture(t)
	a, b := uuid.New(), uuid.New()
	tokenA, tokenB := f.token(a), f.token(b)
	f.me(f.do("GET", "/v1/me", tokenB, ""))

	if me := f.me(f.do("PATCH", "/v1/me", tokenA, `{"main_currency":"USD"}`)); me.Id != a || me.MainCurrency != api.CurrencyCodeUSD {
		t.Fatalf("A = %+v", me)
	}
	if me := f.me(f.do("GET", "/v1/me", tokenB, "")); me.Id != b || me.MainCurrency != api.CurrencyCodeIDR {
		t.Fatalf("B ikut berubah: %+v", me)
	}

	// ID dari query atau body tidak pernah dipakai.
	for _, query := range []string{"?id=", "?user_id=", "?sub="} {
		if me := f.me(f.do("GET", "/v1/me"+query+b.String(), tokenA, "")); me.Id != a {
			t.Fatalf("A membaca profil %s", me.Id)
		}
	}
	for _, field := range []string{"id", "user_id", "sub"} {
		body := `{"main_currency":"EUR","` + field + `":"` + b.String() + `"}`
		f.problem(f.do("PATCH", "/v1/me", tokenA, body), http.StatusBadRequest, api.InvalidRequest)
	}
	if me := f.me(f.do("PATCH", "/v1/me?user_id="+b.String(), tokenA, `{"main_currency":"JPY"}`)); me.Id != a {
		t.Fatalf("A mengubah profil %s", me.Id)
	}
	if me := f.me(f.do("GET", "/v1/me", tokenB, "")); me.MainCurrency != api.CurrencyCodeIDR {
		t.Fatalf("B ikut berubah: %+v", me)
	}
}

func TestUpdateMeValidation(t *testing.T) {
	f := newFixture(t)
	token := f.token(uuid.New())

	bodies := []string{
		"", "{}", "null", "[]", "bukan json",
		`{"main_currency":"XXX"}`,
		`{"main_currency":"usd"}`,
		`{"main_currency":null}`,
		`{"main_currency":1}`,
		`{"MAIN_CURRENCY":"USD"}`,
		`{"main_currency":"USD","Main_Currency":"EUR"}`,
		`{"main_currency":"USD"}{"main_currency":"EUR"}`,
		`{"main_currency":"USD"} sisa`,
	}
	for _, body := range bodies {
		f.problem(f.do("PATCH", "/v1/me", token, body), http.StatusBadRequest, api.InvalidRequest)
	}

	req := httptest.NewRequest("PATCH", "/v1/me", strings.NewReader(`{"main_currency":"USD"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	f.handler.ServeHTTP(res, req)
	f.problem(res, http.StatusBadRequest, api.InvalidRequest)

	if me := f.me(f.do("GET", "/v1/me", token, "")); me.MainCurrency != api.CurrencyCodeIDR {
		t.Fatalf("profil berubah: %+v", me)
	}
}

func TestBodyLimit(t *testing.T) {
	f := newFixture(t)
	token := f.token(uuid.New())
	big := `{"main_currency":"` + strings.Repeat("A", maxBodyBytes) + `"}`
	f.problem(f.do("PATCH", "/v1/me", token, big), http.StatusRequestEntityTooLarge, api.PayloadTooLarge)

	// Tanpa Content-Length, batasnya baru ketahuan saat body dibaca.
	for _, body := range []string{big, `{"main_currency":"USD"}` + strings.Repeat(" ", maxBodyBytes)} {
		req := httptest.NewRequest("PATCH", "/v1/me", io.MultiReader(strings.NewReader(body)))
		req.ContentLength = -1
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		f.handler.ServeHTTP(res, req)
		f.problem(res, http.StatusRequestEntityTooLarge, api.PayloadTooLarge)
	}
}

func TestPendingDeletion(t *testing.T) {
	f := newFixture(t)
	id := uuid.New()
	token := f.token(id)
	f.me(f.do("GET", "/v1/me", token, ""))

	requested := time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC)
	if _, err := testDB.Exec(context.Background(),
		"UPDATE users SET deletion_requested_at = $2 WHERE id = $1", id, requested); err != nil {
		t.Fatal(err)
	}

	me := f.me(f.do("GET", "/v1/me", token, ""))
	if me.DeletionScheduledAt == nil || !me.DeletionScheduledAt.Equal(requested.AddDate(0, 0, 7)) {
		t.Fatalf("deletion_scheduled_at = %v", me.DeletionScheduledAt)
	}
	f.problem(f.do("PATCH", "/v1/me", token, `{"main_currency":"USD"}`),
		http.StatusForbidden, api.AccountPendingDeletion)
}

func TestBadTokensRejected(t *testing.T) {
	f := newFixture(t)
	other := authtest.New()
	t.Cleanup(other.Close)
	other.AddKey("k1")

	id := uuid.New()
	expired := f.project.Claims(id.String())
	expired["exp"] = time.Now().Add(-time.Minute).Unix()

	tokens := map[string]string{
		"tanpa token":  "",
		"palsu":        "abc.def.ghi",
		"kedaluwarsa":  f.project.Token("k1", expired),
		"project lain": other.Token("k1", other.Claims(id.String())),
	}
	for name, token := range tokens {
		t.Run(name, func(t *testing.T) {
			f.t = t
			res := f.do("GET", "/v1/me", token, "")
			f.problem(res, http.StatusUnauthorized, api.Unauthenticated)
			if res.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatal("tanpa WWW-Authenticate")
			}
		})
	}
	if n := userRows(t, id); n != 0 {
		t.Fatalf("token tidak sah membuat %d baris", n)
	}
}

func TestJWKSUnavailable(t *testing.T) {
	f := newFixture(t)
	token := f.token(uuid.New())
	f.project.SetFailing(true)
	f.problem(f.do("GET", "/v1/me", token, ""), http.StatusServiceUnavailable, api.Unavailable)
}

func TestOtherEndpoints(t *testing.T) {
	f := newFixture(t)
	token := f.token(uuid.New())

	routes := []struct{ method, path string }{
		{"POST", "/v1/me/deletion"},
		{"DELETE", "/v1/me/deletion"},
		{"GET", "/v1/me/export"},
		{"POST", "/v1/sync/push"},
		{"GET", "/v1/sync/pull"},
		{"GET", "/v1/assets"},
		{"GET", "/v1/categories"},
		{"GET", "/v1/transactions"},
		{"GET", "/v1/budgets?on=2026-12-24"},
		{"GET", "/v1/recurring-groups"},
		{"GET", "/v1/statistics?from=2026-12-01&to=2026-12-31"},
		{"GET", "/v1/exchange-rates"},
	}
	for _, r := range routes {
		f.problem(f.do(r.method, r.path, token, ""), http.StatusNotImplemented, api.NotImplemented)
		f.problem(f.do(r.method, r.path, "", ""), http.StatusUnauthorized, api.Unauthenticated)
	}

	f.problem(f.do("GET", "/v1/tidak-ada", token, ""), http.StatusNotFound, api.NotFound)
	f.problem(f.do("PUT", "/v1/me", token, ""), http.StatusMethodNotAllowed, api.InvalidRequest)
	f.problem(f.do("GET", "/v1/sync/pull?after=abc", token, ""), http.StatusBadRequest, api.InvalidRequest)
}

func TestLogsHoldNoSensitiveData(t *testing.T) {
	f := newFixture(t)
	id := uuid.New()
	token := f.token(id)
	forged := authtest.Sign(jwt.SigningMethodES256, authtest.NewKey(), "k1", f.project.Claims(id.String()))

	f.do("GET", "/v1/me", token, "")
	f.do("GET", "/v1/me", forged, "")
	f.do("GET", "/v1/transactions?q=rahasia-query", token, "")
	f.do("GET", "/v1/sync/pull?after=rahasia-param", token, "")
	f.do("GET", "/v1/rahasia-path", token, "")
	f.do("PATCH", "/v1/me", token, `{"main_currency":"rahasia-body"}`)
	f.do("PATCH", "/v1/me", token, `{"rahasia_field":15000}`)

	logs := f.logs.String()
	if got := strings.Count(logs, `"msg":"request"`); got != 7 {
		t.Fatalf("baris log = %d: %s", got, logs)
	}
	for _, secret := range []string{"rahasia", "15000", token, forged, strings.Split(token, ".")[1], id.String()} {
		if strings.Contains(logs, secret) {
			t.Fatalf("log memuat %q: %s", secret, logs)
		}
	}
}

func TestPanicBecomesProblem(t *testing.T) {
	logs := &logBuffer{}
	e := echo.New()
	e.HTTPErrorHandler = handleError
	e.Use(logRequests(slog.New(slog.NewJSONHandler(logs, nil))), recoverPanic)
	e.GET("/panic", func(*echo.Context) error { panic("rahasia 15000") })

	f := &fixture{t: t, handler: e, logs: logs}
	f.problem(f.do("GET", "/panic", "", ""), http.StatusInternalServerError, api.InternalError)
	if out := logs.String(); strings.Contains(out, "rahasia") || !strings.Contains(out, "panic bertipe string") {
		t.Fatalf("log: %s", out)
	}
}

func TestGracefulShutdown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	slow := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusNoContent)
	})

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- Serve(ctx, ln, slow, slog.New(slog.DiscardHandler)) }()

	response := make(chan int, 1)
	go func() {
		res, err := http.Get("http://" + ln.Addr().String())
		if err != nil {
			response <- 0
			return
		}
		res.Body.Close()
		response <- res.StatusCode
	}()

	<-started
	cancel()
	select {
	case err := <-stopped:
		t.Fatalf("server berhenti sebelum request selesai: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)

	if code := <-response; code != http.StatusNoContent {
		t.Fatalf("status = %d", code)
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
}
