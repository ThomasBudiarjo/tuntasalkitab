package handlers

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"bible-tracker/internal/reading"
	"bible-tracker/internal/rounds"
)

type historyPage struct {
	infoPage
	rounds.History
	Start   bool
	Wrapped bool
}

func (historyPage) Passage(day int) string { return reading.GetPassageByDayOfYear(day) }
func (historyPage) Date(ms int64) string {
	t := time.UnixMilli(ms).In(rounds.Jakarta)
	return formatDayOfYear(t.Year(), t.YearDay()) + " " + strconv.Itoa(t.Year())
}
func (p historyPage) CompletedDate(raw string) string {
	if t := rounds.CompletionTime(raw); !t.IsZero() {
		return p.Date(t.UnixMilli())
	}
	if len(raw) >= 10 {
		return raw[:10]
	}
	return ""
}

func (h *AccountHandler) History(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	uid := getUserIDFromContext(r)
	user, err := h.queries.GetUserByID(r.Context(), uid)
	if err != nil {
		http.Error(w, "Sesi tidak tersedia", 403)
		return
	}
	token, err := ensureCSRFToken(w, r, h.store)
	if err != nil {
		http.Error(w, "Gagal membuat sesi", 500)
		return
	}
	history, err := rounds.Load(r.Context(), h.db, uid)
	if err != nil {
		log.Print(err)
		http.Error(w, "Gagal memuat riwayat", 500)
		return
	}
	readings, err := wrappedReadings(r.Context(), h.db, uid)
	if err != nil {
		log.Print(err)
		http.Error(w, "Gagal memuat riwayat", 500)
		return
	}
	page := historyPage{infoPage: infoPage{Page: "riwayat", User: user, CSRFToken: token}, History: history, Start: r.URL.Query().Has("mulai"), Wrapped: len(readings) > 0}
	if err = h.templates.ExecuteTemplate(w, "layout.html", page); err != nil {
		log.Print(err)
	}
}

func (h *AccountHandler) SwitchRound(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	if !validCSRFToken(r, h.store) {
		http.Error(w, "Muat ulang riwayat dan coba lagi.", 403)
		return
	}
	version, e1 := strconv.ParseInt(r.PostFormValue("version"), 10, 64)
	restore, e2 := strconv.ParseInt(r.PostFormValue("restore"), 10, 64)
	if e1 != nil || e2 != nil {
		http.Error(w, "Putaran tidak valid", 400)
		return
	}
	err := rounds.Switch(r.Context(), h.db, getUserIDFromContext(r), version, r.PostFormValue("name"), restore)
	switch {
	case errors.Is(err, rounds.ErrInvalid):
		http.Error(w, "Masukkan nama arsip (1–80 karakter).", 400)
	case errors.Is(err, rounds.ErrConflict):
		http.Error(w, "Putaran sudah berubah. Muat ulang riwayat sebelum mencoba lagi.", 409)
	case err != nil:
		log.Print(err)
		http.Error(w, "Gagal mengganti putaran. Muat ulang riwayat dan coba lagi.", 500)
	default:
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}
