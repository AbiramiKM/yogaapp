package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	SessionCookie = "dayoga_session"
	StateCookie   = "dayoga_oauth_state"
	SessionAge    = 7 * 24 * time.Hour
)

type User struct {
	ID      string `json:"id"`
	Subject string `json:"sub"`
	Email   string `json:"email"`
	Name    string `json:"name"`
	Picture string `json:"picture"`
}

type session struct {
	User
	Expires int64 `json:"exp"`
}

func NewState() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func CreateSession(user User) (string, error) {
	value, err := json.Marshal(session{User: user, Expires: time.Now().Add(SessionAge).Unix()})
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(value)
	signature, err := sign(payload)
	if err != nil {
		return "", err
	}
	return payload + "." + signature, nil
}

func ReadSession(r *http.Request) (*User, error) {
	cookie, err := r.Cookie(SessionCookie)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(cookie.Value, ".")
	if len(parts) != 2 {
		return nil, errors.New("invalid session")
	}
	expected, err := sign(parts[0])
	if err != nil {
		return nil, err
	}
	a, errA := base64.RawURLEncoding.DecodeString(parts[1])
	b, errB := base64.RawURLEncoding.DecodeString(expected)
	if errA != nil || errB != nil || !hmac.Equal(a, b) {
		return nil, errors.New("invalid session")
	}
	data, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("invalid session")
	}
	var value session
	if err := json.Unmarshal(data, &value); err != nil || value.Expires <= time.Now().Unix() || value.ID == "" || value.Email == "" {
		return nil, errors.New("expired session")
	}
	return &value.User, nil
}

func SetCookie(w http.ResponseWriter, r *http.Request, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true,
		Secure:   r.TLS != nil || r.Header.Get("x-forwarded-proto") == "https",
		SameSite: http.SameSiteLaxMode,
	})
}

func ClearCookie(w http.ResponseWriter, r *http.Request, name string) {
	SetCookie(w, r, name, "", -1)
}

func sign(value string) (string, error) {
	secret := os.Getenv("AUTH_SESSION_SECRET")
	if secret == "" {
		return "", errors.New("AUTH_SESSION_SECRET is not configured")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(value))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}
