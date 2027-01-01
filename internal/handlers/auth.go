package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"

	"bible-tracker/internal/db"

	"github.com/gorilla/sessions"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// loginNextKey holds the path GoogleCallback redirects to after login.
const loginNextKey = "loginNext"

type AuthHandler struct {
	db          *sql.DB
	queries     *db.Queries
	store       *sessions.CookieStore
	oauthConfig *oauth2.Config
}

func NewAuthHandler(sqlDB *sql.DB, queries *db.Queries, store *sessions.CookieStore) *AuthHandler {
	config := &oauth2.Config{
		ClientID:     os.Getenv("GOOGLE_CLIENT_ID"),
		ClientSecret: os.Getenv("GOOGLE_CLIENT_SECRET"),
		RedirectURL:  os.Getenv("GOOGLE_REDIRECT_URL"),
		Scopes:       []string{"openid", "email", "profile"},
		Endpoint:     google.Endpoint,
	}

	return &AuthHandler{
		db:          sqlDB,
		queries:     queries,
		store:       store,
		oauthConfig: config,
	}
}

func (h *AuthHandler) GoogleLogin(w http.ResponseWriter, r *http.Request) {
	if h.oauthConfig.ClientID == "" {
		http.Error(w, "Google OAuth not configured", http.StatusServiceUnavailable)
		return
	}

	// Only pages about the account ask to come back after login; any other value
	// falls back to "/" so this cannot become an open redirect.
	session, _ := h.store.Get(r, "bible-tracker")
	if next := r.URL.Query().Get("next"); isAllowedLoginNext(next) {
		session.Values[loginNextKey] = next
	} else {
		delete(session.Values, loginNextKey)
	}
	session.Save(r, w)

	state := "random-state" // In production, use a secure random string
	url := h.oauthConfig.AuthCodeURL(state, oauth2.AccessTypeOffline)
	http.Redirect(w, r, url, http.StatusTemporaryRedirect)
}

func isAllowedLoginNext(path string) bool {
	return path == "/hapus-akun" || path == "/api-token" || path == "/wrapped"
}

func (h *AuthHandler) GoogleCallback(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	if code == "" {
		http.Redirect(w, r, "/", http.StatusTemporaryRedirect)
		return
	}

	token, err := h.oauthConfig.Exchange(context.Background(), code)
	if err != nil {
		http.Error(w, "Failed to exchange token", http.StatusInternalServerError)
		return
	}

	client := h.oauthConfig.Client(context.Background(), token)
	resp, err := client.Get("https://www.googleapis.com/oauth2/v2/userinfo")
	if err != nil {
		http.Error(w, "Failed to get user info", http.StatusInternalServerError)
		return
	}
	defer resp.Body.Close()

	var userInfo struct {
		ID    string `json:"id"`
		Email string `json:"email"`
		Name  string `json:"name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&userInfo); err != nil {
		http.Error(w, "Failed to decode user info", http.StatusInternalServerError)
		return
	}

	session, _ := h.store.Get(r, "bible-tracker")
	next := "/"
	if v, _ := session.Values[loginNextKey].(string); isAllowedLoginNext(v) {
		next = v
	}
	delete(session.Values, loginNextKey)
	// Forms opened before sign-in must not act on the new account.
	delete(session.Values, csrfSessionKey)

	existingUser, err := h.queries.GetUserByGoogleID(r.Context(), sql.NullString{String: userInfo.ID, Valid: true})
	if err == nil {
		if anonID, ok := session.Values["userID"].(int64); ok && anonID != existingUser.ID {
			if err := h.mergeGuest(r.Context(), anonID, existingUser.ID); err != nil {
				http.Error(w, "Gagal memindahkan riwayat. Silakan coba lagi.", 500)
				return
			}
		}
		session.Values["userID"] = existingUser.ID
		session.Save(r, w)
		http.Redirect(w, r, next, http.StatusTemporaryRedirect)
		return
	}

	if anonID, ok := session.Values["userID"].(int64); ok {
		err = h.queries.UpdateUserGoogleID(r.Context(), db.UpdateUserGoogleIDParams{
			GoogleID: sql.NullString{String: userInfo.ID, Valid: true},
			Email:    sql.NullString{String: userInfo.Email, Valid: true},
			Name:     sql.NullString{String: userInfo.Name, Valid: true},
			ID:       anonID,
		})
		if err == nil {
			session.Save(r, w)
			http.Redirect(w, r, next, http.StatusTemporaryRedirect)
			return
		}
	}

	user, err := h.queries.CreateUser(r.Context(), db.CreateUserParams{
		GoogleID: sql.NullString{String: userInfo.ID, Valid: true},
		Email:    sql.NullString{String: userInfo.Email, Valid: true},
		Name:     sql.NullString{String: userInfo.Name, Valid: true},
	})
	if err != nil {
		http.Error(w, "Failed to create user", http.StatusInternalServerError)
		return
	}

	session.Values["userID"] = user.ID
	session.Save(r, w)
	http.Redirect(w, r, next, http.StatusTemporaryRedirect)
}

func (h *AuthHandler) mergeGuest(ctx context.Context, guest, target int64) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var anonymous bool
	if err = tx.QueryRowContext(ctx, `SELECT google_id IS NULL FROM users WHERE id=?`, guest).Scan(&anonymous); err == sql.ErrNoRows {
		return nil
	} else if err != nil {
		return err
	}
	if !anonymous {
		return nil
	}
	// Only guest checks are additive. An unchecked guest day must not undo an account check.
	q := h.queries.WithTx(tx)
	if err = q.MergeUserProgress(ctx, db.MergeUserProgressParams{Target: target, Guest: guest}); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE reading_archives SET user_id=? WHERE user_id=?`, target, guest); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM reading_rounds WHERE user_id=?`, guest); err != nil {
		return err
	}
	if err = q.DeleteUserProgress(ctx, guest); err != nil {
		return err
	}
	if err = q.DeleteUser(ctx, guest); err != nil {
		return err
	}
	return tx.Commit()
}

func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	session, _ := h.store.Get(r, "bible-tracker")
	userID, _ := session.Values["userID"].(int64)

	user, err := h.queries.GetUserByID(r.Context(), userID)
	if err == nil && user.GoogleID.Valid {
		delete(session.Values, "userID")
		delete(session.Values, csrfSessionKey)
		session.Save(r, w)
	}

	http.Redirect(w, r, "/", http.StatusTemporaryRedirect)
}
