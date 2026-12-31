package handlers

import (
	"context"
	"database/sql"
	"html/template"
	"net/http"
	"strconv"
	"time"

	"bible-tracker/internal/db"
	"bible-tracker/internal/reading"
	"bible-tracker/internal/rounds"

	"github.com/go-chi/chi/v5"
)

type Handler struct {
	db        *sql.DB
	queries   *db.Queries
	templates *template.Template
}

func New(sqlDB *sql.DB, queries *db.Queries, templates *template.Template) *Handler {
	return &Handler{
		db:        sqlDB,
		queries:   queries,
		templates: templates,
	}
}

type PageData struct {
	User            db.User
	Page            string // selects the main template in layout.html; empty is the tracker
	MonthInfo       reading.MonthInfo
	CompletedCount  int64
	ProgressPercent int
	MissedCount     int
	Announcement    Announcement
	Version         int64
	NewYear         int
	Wrapped         bool // the new year follows the year Wrapped covers
}

// infoPage is the data for the text pages that share layout.html with the
// tracker. Announcement stays nil: the plan notice belongs on the tracker only.
type infoPage struct {
	User         db.User
	Page         string
	Announcement *Announcement
	CSRFToken    string
	Deleted      bool
}

// announcementID is stored client-side once the reader dismisses the notice.
// Bump it whenever the announcement content changes so dismissed clients see
// the new one.
const announcementID = "plan-fix-1"

// Announcement is the notice shown above the tracker.
type Announcement struct {
	ID    string
	Fixes []AnnouncementFix
}

// AnnouncementFix is one corrected day in the reading plan. Now and Missed
// carry their own sabda URLs so a reader who already passed the day can open
// the corrected reading, or just the verses that were skipped, straight from
// the notice.
type AnnouncementFix struct {
	DayOfYear int
	Date      string
	Was       string
	Now       string
	NowURL    string
	Missed    string
	MissedURL string
	Note      string
}

var indonesianMonths = [...]string{
	"Januari", "Februari", "Maret", "April", "Mei", "Juni",
	"Juli", "Agustus", "September", "Oktober", "November", "Desember",
}

// planFixAnnouncement describes the two readings corrected against the source
// plan. The dates are derived from the year because the plan is keyed by day
// of year, so a leap year shifts both by one calendar day.
func planFixAnnouncement(year int) Announcement {
	return Announcement{
		ID: announcementID,
		Fixes: []AnnouncementFix{
			{
				DayOfYear: 195,
				Date:      formatDayOfYear(year, 195),
				Was:       "Yl. 2:12-23",
				Now:       "Yl. 2:12-32",
				NowURL:    passageURL("Yl. 2:12-32"),
				Missed:    "Yoel 2:24-32",
				MissedURL: passageURL("Yl. 2:24-32"),
				Note:      "Salah ketik angka; sembilan ayat tidak pernah terbaca sepanjang tahun.",
			},
			{
				DayOfYear: 241,
				Date:      formatDayOfYear(year, 241),
				Was:       "Yoh. 8:1-20",
				Now:       "Yoh. 7:53-8:20",
				NowURL:    passageURL("Yoh. 7:53-8:20"),
				Missed:    "Yohanes 7:53",
				MissedURL: passageURL("Yoh. 7:53"),
				Note:      "Terlewat di peralihan hari; kini menyatu dengan perikopnya.",
			},
		},
	}
}

// passageURL resolves a plan-style reference to its sabda link using the same
// expansion the day rows use, so the notice and the tracker never drift apart.
func passageURL(ref string) string {
	links := reading.ParsePassages(ref)
	if len(links) == 0 {
		return ""
	}
	return links[0].URL
}

func formatDayOfYear(year, dayOfYear int) string {
	date := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, dayOfYear-1)
	return strconv.Itoa(date.Day()) + " " + indonesianMonths[int(date.Month())-1]
}

type MissedMonth struct {
	MonthName string
	Month     int
	Days      []reading.DayInfo
}

// Existing readers follow the calendar. New rounds start at day one, even in December.
func planDay(now time.Time, started int64) int {
	if started == 0 {
		return min(365, now.YearDay())
	}
	start := time.UnixMilli(started).In(rounds.Jakarta)
	midnight := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, rounds.Jakarta)
	return min(365, 1+int(now.Sub(midnight)/(24*time.Hour)))
}

func (h *Handler) Index(w http.ResponseWriter, r *http.Request) {
	userID := getUserIDFromContext(r)
	now := time.Now().In(rounds.Jakarta)
	year := now.Year()
	var version, started int64
	if err := h.db.QueryRowContext(r.Context(), `SELECT version,started_at FROM reading_rounds WHERE user_id=?`, userID).Scan(&version, &started); err != nil && err != sql.ErrNoRows {
		http.Error(w, "Gagal memuat putaran", 500)
		return
	}
	todayDOY := planDay(now, started)
	month := int(time.Date(year, 1, todayDOY, 0, 0, 0, 0, time.UTC).Month())
	completedDays, first := h.getCompletedDaysMap(r.Context(), userID)
	monthInfo := reading.GetMonthInfo(year, month, completedDays)
	completedCount := int64(len(completedDays))
	user, _ := h.queries.GetUserByID(r.Context(), userID)

	missedCount := 0
	for doy := 1; doy <= todayDOY; doy++ {
		if !completedDays[doy] {
			missedCount++
		}
	}

	data := PageData{
		User:            user,
		MonthInfo:       monthInfo,
		CompletedCount:  completedCount,
		ProgressPercent: int(completedCount * 100 / 365),
		MissedCount:     missedCount,
		Announcement:    planFixAnnouncement(year),
		Version:         version,
	}
	if now.Month() == time.January && completedCount > 0 && first.In(rounds.Jakarta).Year() < year && time.UnixMilli(version).In(rounds.Jakarta).Year() < year {
		data.NewYear = year
		data.Wrapped = year == wrappedYear+1
	}

	setNoStore(w)
	h.templates.ExecuteTemplate(w, "layout.html", data)
}

func (h *Handler) Privacy(w http.ResponseWriter, r *http.Request) {
	user, _ := h.queries.GetUserByID(r.Context(), getUserIDFromContext(r))

	setNoStore(w)
	h.templates.ExecuteTemplate(w, "layout.html", infoPage{User: user, Page: "privasi"})
}

func (h *Handler) CloseTest(w http.ResponseWriter, r *http.Request) {
	user, _ := h.queries.GetUserByID(r.Context(), getUserIDFromContext(r))

	setNoStore(w)
	h.templates.ExecuteTemplate(w, "layout.html", infoPage{User: user, Page: "close-test"})
}

func (h *Handler) GetMonth(w http.ResponseWriter, r *http.Request) {
	userID := getUserIDFromContext(r)

	monthStr := r.URL.Query().Get("month")
	month, err := strconv.Atoi(monthStr)
	if err != nil || month < 1 || month > 12 {
		month = reading.GetCurrentMonth()
	}

	year := time.Now().In(rounds.Jakarta).Year()
	completedDays, _ := h.getCompletedDaysMap(r.Context(), userID)
	monthInfo := reading.GetMonthInfo(year, month, completedDays)

	setNoStore(w)
	h.templates.ExecuteTemplate(w, "month_card", monthInfo)
}

func (h *Handler) ToggleDay(w http.ResponseWriter, r *http.Request) {
	userID := getUserIDFromContext(r)

	dayStr := chi.URLParam(r, "day")
	dayOfYear, err := strconv.Atoi(dayStr)
	if err != nil || dayOfYear < 1 || dayOfYear > 365 {
		http.Error(w, "Invalid day", http.StatusBadRequest)
		return
	}

	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		http.Error(w, "Database error", 500)
		return
	}
	defer tx.Rollback()
	var current int64
	if err = tx.QueryRowContext(r.Context(), `SELECT COALESCE((SELECT version FROM reading_rounds WHERE user_id=?),0)`, userID).Scan(&current); err != nil {
		http.Error(w, "Database error", 500)
		return
	}
	if r.Header.Get("X-Reading-User") != strconv.FormatInt(userID, 10) || r.Header.Get("X-Reading-Round") != strconv.FormatInt(current, 10) {
		w.Header().Set("HX-Refresh", "true")
		w.WriteHeader(409)
		return
	}
	q := h.queries.WithTx(tx)
	progress, err := q.GetProgressByDay(r.Context(), db.GetProgressByDayParams{
		UserID:    userID,
		DayOfYear: int64(dayOfYear),
	})

	var newCompleted bool
	if err == sql.ErrNoRows {
		newCompleted = true
	} else if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	} else {
		newCompleted = !progress.Completed.Bool
	}

	var completedAt sql.NullTime
	if newCompleted {
		completedAt = sql.NullTime{Time: time.Now().UTC(), Valid: true}
	}

	err = q.UpsertProgress(r.Context(), db.UpsertProgressParams{
		UserID:      userID,
		DayOfYear:   int64(dayOfYear),
		Completed:   sql.NullBool{Bool: newCompleted, Valid: true},
		CompletedAt: completedAt,
	})
	if err != nil {
		http.Error(w, "Failed to update progress", http.StatusInternalServerError)
		return
	}

	count, err := q.CountCompletedDays(r.Context(), userID)
	if err != nil || tx.Commit() != nil {
		http.Error(w, "Failed to update progress", 500)
		return
	}
	w.Header().Set("HX-Trigger", `{"readingProgress":{"count":`+strconv.FormatInt(count, 10)+`}}`)
	year := time.Now().In(rounds.Jakarta).Year()
	date := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, dayOfYear-1)
	passage := reading.GetPassageByDayOfYear(dayOfYear)

	dayInfo := reading.DayInfo{
		Day:          date.Day(),
		DayOfYear:    dayOfYear,
		Passage:      passage,
		PassageLinks: reading.ParsePassages(passage),
		Completed:    newCompleted,
	}

	setNoStore(w)
	h.templates.ExecuteTemplate(w, "day_item", dayInfo)
}

func (h *Handler) getCompletedDaysMap(ctx context.Context, userID int64) (map[int]bool, time.Time) {
	completed := make(map[int]bool)
	var first time.Time
	progress, err := h.queries.GetProgress(ctx, userID)
	if err != nil {
		return completed, first
	}

	for _, p := range progress {
		if p.Completed.Bool {
			completed[int(p.DayOfYear)] = true
			if p.CompletedAt.Valid && (first.IsZero() || p.CompletedAt.Time.Before(first)) {
				first = p.CompletedAt.Time
			}
		}
	}
	return completed, first
}

func (h *Handler) GetMissedDays(w http.ResponseWriter, r *http.Request) {
	userID := getUserIDFromContext(r)

	now := time.Now().In(rounds.Jakarta)
	year := now.Year()
	var started int64
	if err := h.db.QueryRowContext(r.Context(), `SELECT started_at FROM reading_rounds WHERE user_id=?`, userID).Scan(&started); err != nil && err != sql.ErrNoRows {
		http.Error(w, "Gagal memuat putaran", 500)
		return
	}
	todayDOY := planDay(now, started)

	completedDays, _ := h.getCompletedDaysMap(r.Context(), userID)

	var months []MissedMonth

	for doy := 1; doy <= todayDOY; doy++ {
		if completedDays[doy] {
			continue
		}
		date := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, doy-1)
		month := int(date.Month())

		if len(months) == 0 || months[len(months)-1].Month != month {
			months = append(months, MissedMonth{
				MonthName: time.Month(month).String(),
				Month:     month,
			})
		}

		passage := reading.GetPassageByDayOfYear(doy)
		months[len(months)-1].Days = append(months[len(months)-1].Days, reading.DayInfo{
			Day:          date.Day(),
			DayOfYear:    doy,
			Passage:      passage,
			PassageLinks: reading.ParsePassages(passage),
			Completed:    false,
		})
	}

	setNoStore(w)
	h.templates.ExecuteTemplate(w, "missed_days", months)
}

// setNoStore prevents browsers from serving stale personalized HTML from the
// HTTP cache, e.g. when navigating back from a passage link on browsers
// without tab support (Kindle).
func setNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
}

func getUserIDFromContext(r *http.Request) int64 {
	if id, ok := r.Context().Value("userID").(int64); ok {
		return id
	}
	return 0
}
