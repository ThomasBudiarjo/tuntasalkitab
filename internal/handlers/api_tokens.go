package handlers

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"bible-tracker/internal/db"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/sessions"
)

const (
	apiTokenPrefix        = "ta_"
	apiTokenDisplayPrefix = 11 // "ta_" + first 8 hex chars
	maxAPITokensPerUser   = 20
	maxAPITokenNameLength = 60

	flashNewTokenKey   = "apiTokenNew"
	flashTokenErrorKey = "apiTokenError"
	defaultAPIBaseURL  = "https://api.tuntasalkitab.com"
)

type APITokenHandler struct {
	queries    *db.Queries
	store      *sessions.CookieStore
	templates  *template.Template
	apiBaseURL string
}

func NewAPITokenHandler(queries *db.Queries, store *sessions.CookieStore, templates *template.Template, apiBaseURL string) *APITokenHandler {
	baseURL := strings.TrimRight(strings.TrimSpace(apiBaseURL), "/")
	if baseURL == "" {
		baseURL = defaultAPIBaseURL
	}
	return &APITokenHandler{
		queries:    queries,
		store:      store,
		templates:  templates,
		apiBaseURL: baseURL,
	}
}

type apiTokenView struct {
	ID         int64
	Name       string
	Prefix     string
	CreatedAt  string
	LastUsedAt string
}

type apiTokenPage struct {
	User         db.User
	Page         string
	Announcement *Announcement
	CSRFToken    string
	Tokens       []apiTokenView
	NewToken     string
	Error        string
	APIBaseURL   string
	MaxTokens    int
}

func (h *APITokenHandler) Page(w http.ResponseWriter, r *http.Request) {
	user, _ := h.queries.GetUserByID(r.Context(), getUserIDFromContext(r))
	data := apiTokenPage{
		User:       user,
		Page:       "api-token",
		APIBaseURL: h.apiBaseURL,
		MaxTokens:  maxAPITokensPerUser,
	}

	if user.GoogleID.Valid {
		csrfToken, err := ensureCSRFToken(w, r, h.store)
		if err != nil {
			http.Error(w, "Failed to create session", http.StatusInternalServerError)
			return
		}
		data.CSRFToken = csrfToken

		session, _ := h.store.Get(r, "bible-tracker")
		dirty := false
		if flashes := session.Flashes(flashNewTokenKey); len(flashes) > 0 {
			if tok, ok := flashes[0].(string); ok {
				data.NewToken = tok
			}
			dirty = true
		}
		if flashes := session.Flashes(flashTokenErrorKey); len(flashes) > 0 {
			if msg, ok := flashes[0].(string); ok {
				data.Error = msg
			}
			dirty = true
		}
		if dirty {
			_ = session.Save(r, w)
		}

		tokens, err := h.queries.ListAPITokensByUser(r.Context(), user.ID)
		if err != nil {
			log.Printf("list api tokens for user %d: %v", user.ID, err)
			http.Error(w, "Gagal memuat daftar token.", http.StatusInternalServerError)
			return
		}
		data.Tokens = make([]apiTokenView, 0, len(tokens))
		for _, t := range tokens {
			created := "-"
			if t.CreatedAt.Valid {
				created = formatIndonesianDate(t.CreatedAt.Time)
			}
			lastUsed := "Belum pernah dipakai"
			if t.LastUsedAt.Valid {
				lastUsed = formatIndonesianDate(t.LastUsedAt.Time)
			}
			data.Tokens = append(data.Tokens, apiTokenView{
				ID:         t.ID,
				Name:       t.Name,
				Prefix:     t.TokenPrefix,
				CreatedAt:  created,
				LastUsedAt: lastUsed,
			})
		}
	}

	setNoStore(w)
	h.templates.ExecuteTemplate(w, "layout.html", data)
}

func (h *APITokenHandler) Docs(w http.ResponseWriter, r *http.Request) {
	user, _ := h.queries.GetUserByID(r.Context(), getUserIDFromContext(r))
	data := apiTokenPage{
		User:       user,
		Page:       "api-docs",
		APIBaseURL: h.apiBaseURL,
	}

	setNoStore(w)
	h.templates.ExecuteTemplate(w, "layout.html", data)
}

func (h *APITokenHandler) Create(w http.ResponseWriter, r *http.Request) {
	user, err := h.queries.GetUserByID(r.Context(), getUserIDFromContext(r))
	if err != nil || !user.GoogleID.Valid {
		http.Error(w, "Silakan masuk dengan Google terlebih dahulu.", http.StatusForbidden)
		return
	}
	if !validCSRFToken(r, h.store) {
		http.Error(w, "Permintaan tidak valid. Muat ulang halaman lalu coba lagi.", http.StatusForbidden)
		return
	}

	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" {
		h.redirectWithError(w, r, "Nama token tidak boleh kosong.")
		return
	}
	if utf8.RuneCountInString(name) > maxAPITokenNameLength {
		h.redirectWithError(w, r, "Nama token maksimal 60 karakter.")
		return
	}

	count, err := h.queries.CountAPITokensByUser(r.Context(), user.ID)
	if err != nil {
		log.Printf("count api tokens for user %d: %v", user.ID, err)
		http.Error(w, "Gagal membuat token. Silakan coba lagi.", http.StatusInternalServerError)
		return
	}
	if count >= maxAPITokensPerUser {
		h.redirectWithError(w, r, "Batas maksimal 20 token aktif sudah tercapai. Cabut token yang tidak dipakai terlebih dahulu.")
		return
	}

	rawToken, prefix, hash, err := generateAPIToken()
	if err != nil {
		log.Printf("generate api token: %v", err)
		http.Error(w, "Gagal membuat token. Silakan coba lagi.", http.StatusInternalServerError)
		return
	}

	_, err = h.queries.CreateAPIToken(r.Context(), db.CreateAPITokenParams{
		UserID:      user.ID,
		Name:        name,
		TokenPrefix: prefix,
		TokenHash:   hash,
	})
	if err != nil {
		log.Printf("create api token for user %d: %v", user.ID, err)
		http.Error(w, "Gagal menyimpan token. Silakan coba lagi.", http.StatusInternalServerError)
		return
	}

	session, _ := h.store.Get(r, "bible-tracker")
	session.AddFlash(rawToken, flashNewTokenKey)
	if err := session.Save(r, w); err != nil {
		log.Printf("save token flash for user %d: %v", user.ID, err)
	}

	setNoStore(w)
	http.Redirect(w, r, "/api-token", http.StatusSeeOther)
}

func (h *APITokenHandler) Delete(w http.ResponseWriter, r *http.Request) {
	user, err := h.queries.GetUserByID(r.Context(), getUserIDFromContext(r))
	if err != nil || !user.GoogleID.Valid {
		http.Error(w, "Silakan masuk dengan Google terlebih dahulu.", http.StatusForbidden)
		return
	}
	if !validCSRFToken(r, h.store) {
		http.Error(w, "Permintaan tidak valid. Muat ulang halaman lalu coba lagi.", http.StatusForbidden)
		return
	}

	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Token tidak valid.", http.StatusBadRequest)
		return
	}

	if _, err := h.queries.DeleteAPIToken(r.Context(), db.DeleteAPITokenParams{
		ID:     id,
		UserID: user.ID,
	}); err != nil {
		log.Printf("delete api token %d for user %d: %v", id, user.ID, err)
		http.Error(w, "Gagal mencabut token. Silakan coba lagi.", http.StatusInternalServerError)
		return
	}

	setNoStore(w)
	http.Redirect(w, r, "/api-token", http.StatusSeeOther)
}

func (h *APITokenHandler) redirectWithError(w http.ResponseWriter, r *http.Request, msg string) {
	session, _ := h.store.Get(r, "bible-tracker")
	session.AddFlash(msg, flashTokenErrorKey)
	_ = session.Save(r, w)
	setNoStore(w)
	http.Redirect(w, r, "/api-token", http.StatusSeeOther)
}

func generateAPIToken() (raw, prefix, hash string, err error) {
	buf := make([]byte, 32)
	if _, err = rand.Read(buf); err != nil {
		return "", "", "", err
	}
	raw = apiTokenPrefix + hex.EncodeToString(buf)
	prefix = raw[:apiTokenDisplayPrefix]
	sum := sha256.Sum256([]byte(raw))
	hash = hex.EncodeToString(sum[:])
	return raw, prefix, hash, nil
}

func formatIndonesianDate(t time.Time) string {
	utc := t.UTC()
	return strconv.Itoa(utc.Day()) + " " + indonesianMonths[int(utc.Month())-1] + " " + strconv.Itoa(utc.Year())
}
