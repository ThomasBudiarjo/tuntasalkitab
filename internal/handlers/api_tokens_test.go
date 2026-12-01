package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"bible-tracker/internal/db"
	"bible-tracker/internal/middleware"

	"database/sql"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/sessions"
	_ "modernc.org/sqlite"
)

type apiTokenFixture struct {
	sqlDB   *sql.DB
	queries *db.Queries
	router  http.Handler
	cookie  *http.Cookie
	userID  int64
	otherID int64
}

func newAPITokenFixture(t *testing.T) *apiTokenFixture {
	t.Helper()
	schema, err := os.ReadFile("../../schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if _, err := sqlDB.Exec(string(schema)); err != nil {
		t.Fatal(err)
	}
	templates, err := template.ParseFS(os.DirFS("../../templates"), "*.html", "partials/*.html")
	if err != nil {
		t.Fatal(err)
	}

	queries := db.New(sqlDB)
	store := sessions.NewCookieStore([]byte("test-session-secret-0123456789"))
	f := &apiTokenFixture{sqlDB: sqlDB, queries: queries}

	for i, email := range []string{"reader@example.com", "other@example.com"} {
		u, err := queries.CreateUser(t.Context(), db.CreateUserParams{
			GoogleID: sql.NullString{String: "google-" + email, Valid: true},
			Email:    sql.NullString{String: email, Valid: true},
			Name:     sql.NullString{String: email, Valid: true},
		})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			f.userID = u.ID
		} else {
			f.otherID = u.ID
		}
	}

	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(middleware.NewSessionMiddleware(store, queries).Handler)
		account := NewAccountHandler(sqlDB, queries, store, templates)
		apiTokens := NewAPITokenHandler(queries, store, templates, "https://api.tuntasalkitab.com")
		r.Get("/api-docs", apiTokens.Docs)
		r.Get("/api-token", apiTokens.Page)
		r.Post("/api-token", apiTokens.Create)
		r.Post("/api-token/{id}/hapus", apiTokens.Delete)
		r.Get("/hapus-akun", account.DeletePage)
		r.Post("/hapus-akun", account.Delete)
	})
	f.router = r

	rec := httptest.NewRecorder()
	if err := middleware.SetUserID(rec, httptest.NewRequest("GET", "/", nil), store, f.userID); err != nil {
		t.Fatal(err)
	}
	f.cookie = rec.Result().Cookies()[0]
	return f
}

func (f *apiTokenFixture) do(t *testing.T, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	if _, err := req.Cookie(f.cookie.Name); err != nil {
		return rec
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == f.cookie.Name {
			f.cookie = c
		}
	}
	return rec
}

func (f *apiTokenFixture) get(t *testing.T, path string, withCookie bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	if withCookie {
		req.AddCookie(f.cookie)
	}
	return f.do(t, req)
}

func (f *apiTokenFixture) postForm(t *testing.T, path string, values url.Values, withCookie bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", path, strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if withCookie {
		req.AddCookie(f.cookie)
	}
	return f.do(t, req)
}

var newTokenPattern = regexp.MustCompile(`id="new-api-token"[^>]*>(ta_[0-9a-f]{64})<`)

func TestAPITokenLifecycle(t *testing.T) {
	f := newAPITokenFixture(t)

	// Anonymous visitor sees Google login prompt, not the create form.
	anon := f.get(t, "/api-token", false)
	if anon.Code != http.StatusOK || !strings.Contains(anon.Body.String(), "/auth/google?next=/api-token") {
		t.Fatalf("anonymous GET /api-token: status %d", anon.Code)
	}

	// Signed-in user gets CSRF token.
	page := f.get(t, "/api-token", true)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "reader@example.com") {
		t.Fatalf("signed-in GET /api-token: status %d", page.Code)
	}
	m := csrfField.FindStringSubmatch(page.Body.String())
	if m == nil {
		t.Fatal("GET /api-token: missing csrf_token")
	}
	csrf := m[1]

	// Reject missing/bad CSRF or unauthenticated POST.
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"missing csrf": f.postForm(t, "/api-token", url.Values{"name": {"Widget"}}, true),
		"wrong csrf":   f.postForm(t, "/api-token", url.Values{"name": {"Widget"}, "csrf_token": {"bad"}}, true),
		"no session":   f.postForm(t, "/api-token", url.Values{"name": {"Widget"}, "csrf_token": {csrf}}, false),
	} {
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", name, rec.Code)
		}
	}

	// Create token -> PRG redirect to /api-token.
	createRec := f.postForm(t, "/api-token", url.Values{"name": {"Dashboard Pribadi"}, "csrf_token": {csrf}}, true)
	if createRec.Code != http.StatusSeeOther || createRec.Header().Get("Location") != "/api-token" {
		t.Fatalf("POST /api-token: status %d location %q", createRec.Code, createRec.Header().Get("Location"))
	}

	// Next GET reveals the raw token once.
	afterCreate := f.get(t, "/api-token", true)
	if afterCreate.Code != http.StatusOK {
		t.Fatalf("GET /api-token after create: status %d", afterCreate.Code)
	}
	tokMatch := newTokenPattern.FindStringSubmatch(afterCreate.Body.String())
	if tokMatch == nil {
		t.Fatalf("expected raw token revealed once in page")
	}
	rawToken := tokMatch[1]

	// Reloading /api-token must NOT reveal the raw token again, only the prefix and name.
	reload := f.get(t, "/api-token", true)
	if strings.Contains(reload.Body.String(), rawToken) {
		t.Fatal("raw token was revealed more than once")
	}
	if !strings.Contains(reload.Body.String(), "Dashboard Pribadi") || !strings.Contains(reload.Body.String(), rawToken[:apiTokenDisplayPrefix]) {
		t.Fatal("expected token name and prefix in list")
	}

	// Verify DB stores SHA-256 hash, never the raw token.
	tokens, err := f.queries.ListAPITokensByUser(t.Context(), f.userID)
	if err != nil || len(tokens) != 1 {
		t.Fatalf("ListAPITokensByUser: len=%d err=%v", len(tokens), err)
	}
	wantHash := sha256.Sum256([]byte(rawToken))
	if tokens[0].TokenHash != hex.EncodeToString(wantHash[:]) {
		t.Fatalf("stored hash mismatch: got %s", tokens[0].TokenHash)
	}

	// Seed a token for the other user; current user must not be able to revoke it.
	otherTok, err := f.queries.CreateAPIToken(t.Context(), db.CreateAPITokenParams{
		UserID:      f.otherID,
		Name:        "Other User Token",
		TokenPrefix: "ta_12345678",
		TokenHash:   strings.Repeat("a", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	delOther := f.postForm(t, "/api-token/"+strconv.FormatInt(otherTok.ID, 10)+"/hapus", url.Values{"csrf_token": {csrf}}, true)
	if delOther.Code != http.StatusSeeOther {
		t.Fatalf("revoke other user token: status %d", delOther.Code)
	}
	if otherCount, err := f.queries.CountAPITokensByUser(t.Context(), f.otherID); err != nil || otherCount != 1 {
		t.Fatalf("other user token was deleted: count=%d err=%v", otherCount, err)
	}

	// Revoke own token.
	delOwn := f.postForm(t, "/api-token/"+strconv.FormatInt(tokens[0].ID, 10)+"/hapus", url.Values{"csrf_token": {csrf}}, true)
	if delOwn.Code != http.StatusSeeOther {
		t.Fatalf("revoke own token: status %d", delOwn.Code)
	}
	if ownCount, err := f.queries.CountAPITokensByUser(t.Context(), f.userID); err != nil || ownCount != 0 {
		t.Fatalf("own token not deleted: count=%d err=%v", ownCount, err)
	}
}

func TestDeleteAccountRemovesAPITokens(t *testing.T) {
	f := newAPITokenFixture(t)

	for _, pair := range []struct {
		userID int64
		hash   string
	}{
		{f.userID, strings.Repeat("1", 64)},
		{f.otherID, strings.Repeat("2", 64)},
	} {
		if _, err := f.queries.CreateAPIToken(t.Context(), db.CreateAPITokenParams{
			UserID:      pair.userID,
			Name:        "Token",
			TokenPrefix: "ta_00000000",
			TokenHash:   pair.hash,
		}); err != nil {
			t.Fatal(err)
		}
	}

	page := f.get(t, "/hapus-akun", true)
	m := csrfField.FindStringSubmatch(page.Body.String())
	if m == nil {
		t.Fatal("missing csrf_token on /hapus-akun")
	}
	rec := f.postForm(t, "/hapus-akun", url.Values{"csrf_token": {m[1]}}, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /hapus-akun: status %d", rec.Code)
	}

	if count, err := f.queries.CountAPITokensByUser(t.Context(), f.userID); err != nil || count != 0 {
		t.Fatalf("deleted user's tokens remain: count=%d err=%v", count, err)
	}
	if count, err := f.queries.CountAPITokensByUser(t.Context(), f.otherID); err != nil || count != 1 {
		t.Fatalf("other user's tokens affected: count=%d err=%v", count, err)
	}
}

func TestAPIDocsPage(t *testing.T) {
	f := newAPITokenFixture(t)

	// Accessible publicly without login.
	rec := f.get(t, "/api-docs", false)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api-docs: status %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Dokumentasi API", "https://api.tuntasalkitab.com/api/v1/openapi.yaml", "/api/v1/progress", "/api/v1/me"} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /api-docs missing %q", want)
		}
	}
}
