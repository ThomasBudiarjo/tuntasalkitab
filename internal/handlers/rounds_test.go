package handlers

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"bible-tracker/internal/rounds"
)

func TestRoundLifecycle(t *testing.T) {
	f := newAccountFixture(t)
	ctx := t.Context()
	if _, err := f.sqlDB.Exec(`UPDATE reading_progress SET completed_at='2026-12-31 18:00:00' WHERE day_of_year=2`); err != nil {
		t.Fatal(err)
	}
	page := func() string {
		req := httptest.NewRequest("GET", "/riwayat", nil)
		req.AddCookie(f.cookie)
		return f.do(t, req).Body.String()
	}
	initial := page()
	if !strings.Contains(initial, `value="Bacaan 2027"`) {
		t.Errorf("expected year of first reading in WIB")
	}
	token := csrfField.FindStringSubmatch(initial)[1]
	post := func(version, id int64, csrf string, want int) {
		t.Helper()
		form := url.Values{"name": {"Keluarga"}, "csrf_token": {csrf}, "version": {fmt.Sprint(version)}, "restore": {fmt.Sprint(id)}}
		req := httptest.NewRequest("POST", "/riwayat", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(f.cookie)
		if w := f.do(t, req); w.Code != want {
			t.Fatalf("expected %d, got %d %s", want, w.Code, w.Body.String())
		}
	}
	load := func() rounds.History {
		h, err := rounds.Load(ctx, f.sqlDB, f.userID)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	post(0, 0, "bad", 403)
	post(0, 0, token, 303)
	post(0, 0, token, 409)
	h := load()
	if h.Completed != 0 || len(h.Archives) != 1 || len(h.Archives[0].Days) != 3 || !strings.Contains(page(), "1 Januari 2027") {
		t.Fatalf("archive: %+v", h)
	}
	id := h.Archives[0].ID
	if err := rounds.Switch(ctx, f.sqlDB, f.otherID, 0, "Other", id); err != rounds.ErrConflict {
		t.Fatalf("cross-account restore: %v", err)
	}
	for _, v := range []int64{0, h.Version} {
		req := httptest.NewRequest("POST", "/toggle/12", nil)
		req.Header.Set("X-Reading-User", fmt.Sprint(f.userID))
		req.Header.Set("X-Reading-Round", fmt.Sprint(v))
		req.AddCookie(f.cookie)
		if w := f.do(t, req); (v == 0 && w.Code != 409) || (v != 0 && w.Code != 200) {
			t.Fatalf("toggle version %d: %d", v, w.Code)
		}
	}
	post(h.Version, id, token, 303)
	h = load()
	if h.Name != "Keluarga" || h.Completed != 3 || len(h.Archives) != 1 || len(h.Archives[0].Days) != 1 || h.Archives[0].Days[0].Day != 12 {
		t.Fatalf("restore: %+v", h)
	}
	var raw string
	if err := f.sqlDB.QueryRow(`SELECT CAST(completed_at AS TEXT) FROM reading_progress WHERE user_id=? AND day_of_year=2`, f.userID).Scan(&raw); err != nil || raw != "2026-12-31 18:00:00" {
		t.Fatal(raw, err)
	}
	if f.post(t, token, true).Code != 200 {
		t.Fatal("delete failed")
	}
	var remaining int
	if err := f.sqlDB.QueryRow(`SELECT (SELECT count(*) FROM reading_rounds)+(SELECT count(*) FROM reading_archives)+(SELECT count(*) FROM archived_days)`).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatal(remaining, err)
	}
}

func TestStaleTabAfterLogout(t *testing.T) {
	f := newAccountFixture(t)
	get := func(path string) string {
		req := httptest.NewRequest("GET", path, nil)
		req.AddCookie(f.cookie)
		return f.do(t, req).Body.String()
	}
	old := csrfField.FindStringSubmatch(get("/riwayat"))[1]
	get("/logout")
	if csrfField.FindStringSubmatch(get("/riwayat"))[1] == old {
		t.Error("old confirmation remains valid after logout")
	}
	req := httptest.NewRequest("POST", "/toggle/12", nil)
	req.AddCookie(f.cookie)
	req.Header.Set("X-Reading-User", fmt.Sprint(f.userID))
	req.Header.Set("X-Reading-Round", "0")
	if w := f.do(t, req); w.Code != 409 {
		t.Errorf("old tab toggle returned %d", w.Code)
	}
}

func TestArchiveRollbackAndGuestMerge(t *testing.T) {
	f := newAccountFixture(t)
	ctx := t.Context()
	guest, err := f.queries.CreateAnonymousUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := f.sqlDB.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`WITH RECURSIVE days(d) AS (VALUES(1) UNION ALL SELECT d+1 FROM days WHERE d<365) INSERT INTO reading_progress(user_id,day_of_year,completed) SELECT ?,d,1 FROM days`, guest.ID)
	exec(`CREATE TRIGGER fail_switch BEFORE INSERT ON reading_rounds BEGIN SELECT RAISE(ABORT,'rollback'); END`)
	if err := rounds.Switch(ctx, f.sqlDB, guest.ID, 0, "Tuntas", 0); err == nil {
		t.Fatal("expected rollback")
	}
	if h, err := rounds.Load(ctx, f.sqlDB, guest.ID); err != nil || h.Completed != 365 || len(h.Archives) != 0 {
		t.Fatal(h, err)
	}
	exec(`DROP TRIGGER fail_switch`)
	if err := rounds.Switch(ctx, f.sqlDB, guest.ID, 0, "Tuntas", 0); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE reading_progress SET completed=1 WHERE user_id=? AND day_of_year IN(1,99)`, guest.ID)
	auth := NewAuthHandler(f.sqlDB, f.queries, nil)
	if err := auth.mergeGuest(ctx, guest.ID, f.userID); err != nil {
		t.Fatal(err)
	}
	if h, err := rounds.Load(ctx, f.sqlDB, f.userID); err != nil || h.Completed != 4 || h.Finished != 1 || len(h.Archives) != 1 {
		t.Fatal(h, err)
	}
}

func TestPlanDayAcrossNewYear(t *testing.T) {
	start := time.Date(2026, 12, 31, 23, 59, 0, 0, rounds.Jakarta)
	if planDay(start, 0) != 365 || planDay(start, start.UnixMilli()) != 1 || planDay(start.Add(time.Minute), start.UnixMilli()) != 2 {
		t.Fatal("expected rollover at midnight WIB without resetting the round")
	}
}
