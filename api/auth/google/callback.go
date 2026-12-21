package google

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/abiramikk/yogaapp/pkg/auth"
	"github.com/abiramikk/yogaapp/pkg/store"
)

type googleTokens struct {
	AccessToken string `json:"access_token"`
}

type googleProfile struct {
	Subject       string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
	Picture       string `json:"picture"`
}

func Callback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	appURL := os.Getenv("APP_URL")
	if appURL == "" {
		appURL = "https://yogaapp-lime.vercel.app"
	}
	// fail logs why the callback failed (never tokens, codes or secrets) and
	// sends the browser back to the app with a coarse reason.
	fail := func(reason string, detail ...any) {
		log.Printf("google oauth callback failed: reason=%s %s", reason, fmt.Sprint(detail...))
		auth.ClearCookie(w, r, auth.StateCookie)
		http.Redirect(w, r, appURL+"/?oauth=error&reason="+url.QueryEscape(reason), http.StatusFound)
	}
	query := r.URL.Query()
	log.Printf("google oauth callback received: host=%s has_code=%v has_state=%v has_error=%v", r.Host, query.Get("code") != "", query.Get("state") != "", query.Get("error") != "")
	if query.Get("error") != "" {
		fail("google_denied", "google_error=", query.Get("error"))
		return
	}
	stateCookie, err := r.Cookie(auth.StateCookie)
	if err != nil || query.Get("state") == "" || stateCookie.Value != query.Get("state") {
		fail("invalid_state", "state_cookie_present=", err == nil, " state_param_present=", query.Get("state") != "")
		return
	}
	code := query.Get("code")
	clientID, clientSecret, redirectURI := os.Getenv("GOOGLE_CLIENT_ID"), os.Getenv("GOOGLE_CLIENT_SECRET"), os.Getenv("GOOGLE_REDIRECT_URI")
	if code == "" || clientID == "" || clientSecret == "" || redirectURI == "" {
		fail("oauth_configuration", "code_present=", code != "", " client_id_set=", clientID != "", " client_secret_set=", clientSecret != "", " redirect_uri_set=", redirectURI != "")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	tokenForm := url.Values{"code": {code}, "client_id": {clientID}, "client_secret": {clientSecret}, "redirect_uri": {redirectURI}, "grant_type": {"authorization_code"}}
	tokenRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://oauth2.googleapis.com/token", strings.NewReader(tokenForm.Encode()))
	if err != nil {
		fail("token_exchange", err)
		return
	}
	tokenRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenResponse, err := http.DefaultClient.Do(tokenRequest)
	if err != nil {
		fail("token_exchange", err)
		return
	}
	defer tokenResponse.Body.Close()
	var tokens googleTokens
	if tokenResponse.StatusCode != http.StatusOK || json.NewDecoder(tokenResponse.Body).Decode(&tokens) != nil || tokens.AccessToken == "" {
		fail("token_exchange", "google_status=", tokenResponse.StatusCode)
		return
	}
	profileRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://openidconnect.googleapis.com/v1/userinfo", nil)
	if err != nil {
		fail("profile_lookup", err)
		return
	}
	profileRequest.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	profileResponse, err := http.DefaultClient.Do(profileRequest)
	if err != nil {
		fail("profile_lookup", err)
		return
	}
	defer profileResponse.Body.Close()
	var profile googleProfile
	if profileResponse.StatusCode != http.StatusOK || json.NewDecoder(profileResponse.Body).Decode(&profile) != nil || profile.Subject == "" || profile.Email == "" || !profile.EmailVerified {
		fail("profile_lookup", "google_status=", profileResponse.StatusCode, " has_sub=", profile.Subject != "", " has_email=", profile.Email != "", " email_verified=", profile.EmailVerified)
		return
	}
	user, err := store.UpsertGoogleUser(ctx, auth.User{Subject: profile.Subject, Email: profile.Email, Name: profile.Name, Picture: profile.Picture})
	if err != nil {
		fail("profile_save", err)
		return
	}
	session, err := auth.CreateSession(user)
	if err != nil {
		fail("session_create", err)
		return
	}
	auth.ClearCookie(w, r, auth.StateCookie)
	auth.SetCookie(w, r, auth.SessionCookie, session, int(auth.SessionAge.Seconds()))
	log.Printf("google oauth callback succeeded: user_id=%s", user.ID)
	http.Redirect(w, r, appURL+"/?oauth=success", http.StatusFound)
}
