package handlers

import (
	"testing"
	"time"

	"bible-tracker/internal/rounds"
)

func TestWrapped(t *testing.T) {
	f := newAccountFixture(t)
	ctx := t.Context()
	h := New(f.sqlDB, f.queries, nil)
	check := func(user int64, day int, at string) {
		t.Helper()
		if _, err := f.sqlDB.Exec(`INSERT INTO reading_progress(user_id,day_of_year,completed,completed_at) VALUES(?,?,1,?)
 ON CONFLICT(user_id,day_of_year) DO UPDATE SET completed=1,completed_at=excluded.completed_at`, user, day, at); err != nil {
			t.Fatal(err)
		}
	}
	// The three timestamp formats found in production. Dates are read in WIB.
	check(f.userID, 1, "2025-12-31 21:23:17.417810081+08:00") // still 2025: read, but no rhythm
	check(f.userID, 2, "2026-03-01 18:30:00")                 // 2 March, 01.30
	check(f.userID, 3, "2026-03-03 14:00:00.123456789+00:00")
	check(f.userID, 4, "2026-03-04 14:00:00.123456789+00:00")
	for day := 5; day <= 24; day++ { // catching up in one sitting is one active day
		check(f.userID, day, "2026-04-10 02:00:00")
	}
	check(f.userID, 25, "2026-12-31 16:59:59.9+00:00") // last second of 2026
	check(f.userID, 26, "2026-12-31 17:00:00.1+00:00") // already 2027
	check(f.otherID, 1, "2026-05-01 02:00:00")

	verify := func(when string) wrappedPage {
		t.Helper()
		page, err := h.loadWrapped(ctx, f.userID)
		if err != nil {
			t.Fatal(err)
		}
		s := page.Stats
		if len(s.Readings) != 25 || s.ActiveDays != 5 {
			t.Errorf("%s: %d readings on %d days, want 25 on 5", when, len(s.Readings), s.ActiveDays)
		}
		if s.Streak == nil || page.Date(s.Streak.From) != "2 Maret" || page.Date(s.Streak.To) != "4 Maret" {
			t.Errorf("%s: streak %+v, want 2-4 Maret", when, s.Streak)
		}
		if s.Gap == nil || s.Gap.Days() != 264 || page.Date(s.Gap.Return()) != "31 Desember" || s.AfterGap != 1 {
			t.Errorf("%s: gap %+v, %d after, want 264 days until 31 Desember, 1 after", when, s.Gap, s.AfterGap)
		}
		if s.BestMonth != "Maret" || s.BestMonthDays != 3 || s.PeakCount != 20 || page.Date(s.PeakDate) != "10 April" {
			t.Errorf("%s: best month %s (%d), peak %d", when, s.BestMonth, s.BestMonthDays, s.PeakCount)
		}
		if s.Period == nil || s.Period.Name != "Malam" || s.Period.Days != 4 {
			t.Errorf("%s: period %+v, want Malam on 4 days", when, s.Period)
		}
		if s.Readers != 2 || s.TotalReadings != 26 {
			t.Errorf("%s: %d readers, %d readings, want 2 and 26", when, s.Readers, s.TotalReadings)
		}
		return page
	}

	if page := verify("active round"); page.NewRound || page.Current != 26 {
		t.Errorf("before switching: %+v", page)
	}
	if err := rounds.Switch(ctx, f.sqlDB, f.userID, 0, "Bacaan 2026", 0); err != nil {
		t.Fatal(err)
	}
	page := verify("archived round")
	if want := time.Now().In(rounds.Jakarta).Year() > wrappedYear; page.NewRound != want || page.Current != 0 {
		t.Errorf("after switching: new round %v, current %d", page.NewRound, page.Current)
	}
}

func TestWrappedOmitsRhythmWithoutData(t *testing.T) {
	var readings []wrappedReading
	for day := 1; day <= 227; day++ {
		readings = append(readings, wrappedReading{Day: day, Date: 351, Minute: 60})
	}
	s := summarize(readings)
	if s.Streak != nil || s.Gap != nil || s.Period != nil || s.BestMonth != "" {
		t.Errorf("one sitting is not a rhythm: %+v", s)
	}
}
