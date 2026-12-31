package handlers

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"bible-tracker/internal/db"
	"bible-tracker/internal/reading"
	"bible-tracker/internal/rounds"
)

// wrappedYear is the year /wrapped looks back on, in WIB.
const wrappedYear = 2026

// wrappedReading is one plan day checked by the end of wrappedYear. Date is the
// day of the year it was checked on, or 0 for the few checks made before the
// year began: they count as read but say nothing about the year's rhythm.
type wrappedReading struct {
	Day    int `json:"day"`
	Date   int `json:"date"`
	Minute int `json:"minute"`
}

// dateSpan is an inclusive range of days of wrappedYear.
type dateSpan struct {
	From int `json:"from"`
	To   int `json:"to"`
}

func (s dateSpan) Days() int   { return s.To - s.From + 1 }
func (s dateSpan) Return() int { return s.To + 1 } // first day after a gap

type dayPeriod struct {
	Name  string `json:"-"`
	Clock string `json:"-"`
	From  int    `json:"from"` // hour, inclusive
	To    int    `json:"to"`   // hour, exclusive; may wrap past midnight
	Days  int    `json:"-"`
}

// wrappedStats separates what was read (Readings, Books) from the rhythm of
// checking. A reader can check months of readings in one sitting, so rhythm
// counts active days, never readings, and stays empty when there is too little
// of it to say anything true.
type wrappedStats struct {
	Readings []wrappedReading       `json:"readings"`
	Books    []reading.BookProgress `json:"books"`
	Streak   *dateSpan              `json:"streak"`
	Gap      *dateSpan              `json:"gap"`
	Period   *dayPeriod             `json:"period"`
	Readers  int                    `json:"readers"`

	Finishers     int    `json:"-"`
	TotalReadings int    `json:"-"`
	ActiveDays    int    `json:"-"`
	BestMonth     string `json:"-"`
	BestMonthDays int    `json:"-"`
	PeakDate      int    `json:"-"`
	PeakCount     int    `json:"-"`
	AfterGap      int    `json:"-"`
}

type wrappedPage struct {
	User  db.User
	Stats wrappedStats
	// The closing choice follows the round as it is now, not as the year ended.
	Current  int
	NewRound bool
}

func (wrappedPage) Year() int           { return wrappedYear }
func (wrappedPage) NextYear() int       { return wrappedYear + 1 }
func (wrappedPage) Date(day int) string { return formatDayOfYear(wrappedYear, day) }
func (wrappedPage) Sub(a, b int) int    { return a - b }
func (p wrappedPage) Percent() int      { return len(p.Stats.Readings) * 100 / 365 }
func (p wrappedPage) FirstName() string {
	first, _, _ := strings.Cut(strings.TrimSpace(p.User.Name.String), " ")
	return first
}

// Num writes n with Indonesian thousands separators.
func (wrappedPage) Num(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return s
}

func (p wrappedPage) Chapters() (n int) {
	for _, b := range p.Stats.Books {
		n += b.Read
	}
	return n
}

func (p wrappedPage) FinishedBooks() (n int) {
	for _, b := range p.Stats.Books {
		if b.Read == b.Total {
			n++
		}
	}
	return n
}

// LongestBook is the finished book with the most chapters.
func (p wrappedPage) LongestBook() (longest reading.BookProgress) {
	for _, b := range p.Stats.Books {
		if b.Read == b.Total && b.Total > longest.Total {
			longest = b
		}
	}
	return longest
}

// NearestBook is the unfinished book closest to done, once at least half read.
func (p wrappedPage) NearestBook() *reading.BookProgress {
	var nearest *reading.BookProgress
	for i, b := range p.Stats.Books {
		if b.Read == b.Total || b.Read*2 < b.Total {
			continue
		}
		if nearest == nil || b.Read*nearest.Total > nearest.Read*b.Total {
			nearest = &p.Stats.Books[i]
		}
	}
	return nearest
}

func (h *Handler) Wrapped(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	page, err := h.loadWrapped(r.Context(), getUserIDFromContext(r))
	if err != nil {
		log.Print(err)
		http.Error(w, "Gagal memuat Wrapped. Silakan coba lagi.", http.StatusInternalServerError)
		return
	}
	if err := h.templates.ExecuteTemplate(w, "wrapped.html", page); err != nil {
		log.Print(err)
	}
}

func (h *Handler) loadWrapped(ctx context.Context, userID int64) (wrappedPage, error) {
	var page wrappedPage
	user, err := h.queries.GetUserByID(ctx, userID)
	if err != nil && err != sql.ErrNoRows {
		return page, err
	}
	page.User = user

	var version int64
	if err := h.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT version FROM reading_rounds WHERE user_id=?),0),
 (SELECT count(*) FROM reading_progress WHERE user_id=? AND completed=1)`, userID, userID).Scan(&version, &page.Current); err != nil {
		return page, err
	}
	page.NewRound = version != 0 && time.UnixMilli(version).In(rounds.Jakarta).Year() > wrappedYear

	readings, err := wrappedReadings(ctx, h.db, userID)
	if err != nil {
		return page, err
	}
	page.Stats = summarize(readings)

	// Checks from this year's last seven hours in UTC already belong to the next
	// year in WIB. Every check near that boundary is stored in UTC.
	end := time.Date(wrappedYear+1, 1, 1, 0, 0, 0, 0, rounds.Jakarta).UTC().Format(time.DateTime)
	err = h.db.QueryRowContext(ctx, `WITH checks AS (
 SELECT user_id,day_of_year,completed_at FROM reading_progress WHERE completed=1
 UNION ALL SELECT a.user_id,d.day_of_year,d.completed_at FROM archived_days d JOIN reading_archives a ON a.id=d.archive_id
), readers AS (
 SELECT count(DISTINCT day_of_year) n FROM checks WHERE substr(CAST(completed_at AS TEXT),1,19)<? GROUP BY user_id
) SELECT count(*),COALESCE(sum(n),0),COALESCE(sum(n=365),0) FROM readers`, end).
		Scan(&page.Stats.Readers, &page.Stats.TotalReadings, &page.Stats.Finishers)
	return page, err
}

// wrappedReadings returns each plan day the reader checked by the end of
// wrappedYear, in the order they checked them. Archived rounds count too, so
// starting over in January does not erase the year.
func wrappedReadings(ctx context.Context, sqlDB *sql.DB, userID int64) ([]wrappedReading, error) {
	rows, err := sqlDB.QueryContext(ctx, `SELECT day_of_year,COALESCE(CAST(completed_at AS TEXT),'') FROM reading_progress WHERE user_id=? AND completed=1
 UNION ALL SELECT d.day_of_year,COALESCE(CAST(d.completed_at AS TEXT),'') FROM archived_days d JOIN reading_archives a ON a.id=d.archive_id WHERE a.user_id=?`, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type check struct {
		day int
		at  time.Time
	}
	var checks []check
	for rows.Next() {
		var c check
		var raw string
		if err := rows.Scan(&c.day, &raw); err != nil {
			return nil, err
		}
		if c.at = rounds.CompletionTime(raw); !c.at.IsZero() && c.at.Year() <= wrappedYear {
			checks = append(checks, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(checks, func(a, b check) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		return a.day - b.day
	})
	readings := []wrappedReading{}
	seen := make(map[int]bool)
	for _, c := range checks {
		if seen[c.day] {
			continue
		}
		seen[c.day] = true
		entry := wrappedReading{Day: c.day, Minute: c.at.Hour()*60 + c.at.Minute()}
		if c.at.Year() == wrappedYear {
			entry.Date = c.at.YearDay()
		}
		readings = append(readings, entry)
	}
	return readings, nil
}

func summarize(readings []wrappedReading) wrappedStats {
	completed := make(map[int]bool, len(readings))
	perDate := make(map[int]int)
	periods := []dayPeriod{
		{Name: "Pagi", Clock: "04.00 dan 10.00", From: 4, To: 10},
		{Name: "Siang", Clock: "10.00 dan 15.00", From: 10, To: 15},
		{Name: "Sore", Clock: "15.00 dan 18.00", From: 15, To: 18},
		{Name: "Malam", Clock: "18.00 dan 04.00", From: 18, To: 4},
	}
	periodSeen := make(map[[2]int]bool)
	for _, r := range readings {
		completed[r.Day] = true
		if r.Date == 0 {
			continue
		}
		perDate[r.Date]++
		for i := range periods {
			p := &periods[i]
			hour := r.Minute / 60
			in := hour >= p.From && hour < p.To
			if p.From > p.To {
				in = hour >= p.From || hour < p.To
			}
			if key := [2]int{i, r.Date}; in && !periodSeen[key] {
				periodSeen[key] = true
				p.Days++
			}
		}
	}

	s := wrappedStats{Readings: readings, Books: reading.Books(completed), ActiveDays: len(perDate)}
	var months [12]int
	var streak dateSpan
	var gap dateSpan
	previous := 0
	for date := 1; date <= 365; date++ {
		count := perDate[date]
		if count == 0 {
			continue
		}
		months[time.Date(wrappedYear, 1, date, 0, 0, 0, 0, time.UTC).Month()-1]++
		if count > s.PeakCount {
			s.PeakDate, s.PeakCount = date, count
		}
		if previous == 0 || previous != date-1 {
			if previous != 0 && date-previous-1 > gap.Days() {
				gap = dateSpan{previous + 1, date - 1}
			}
			streak = dateSpan{date, date}
		} else {
			streak.To = date
		}
		if s.Streak == nil || streak.Days() > s.Streak.Days() {
			longest := streak
			s.Streak = &longest
		}
		previous = date
	}
	if s.Streak != nil && s.Streak.Days() < 3 {
		s.Streak = nil
	}
	if gap.From > 0 && gap.Days() >= 7 {
		s.Gap = &gap
		for _, r := range readings {
			if r.Date > gap.To {
				s.AfterGap++
			}
		}
	}
	activeMonths := 0
	for i, days := range months {
		if days > 0 {
			activeMonths++
		}
		if days > s.BestMonthDays {
			s.BestMonth, s.BestMonthDays = indonesianMonths[i], days
		}
	}
	if activeMonths < 2 {
		s.BestMonth, s.BestMonthDays = "", 0
	}
	if s.ActiveDays >= 5 {
		best := slices.MaxFunc(periods, func(a, b dayPeriod) int { return a.Days - b.Days })
		s.Period = &best
	}
	return s
}
