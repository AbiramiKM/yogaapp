package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/abiramikk/yogaapp/api/auth/google"
	"github.com/abiramikk/yogaapp/api/onboarding"
	"github.com/abiramikk/yogaapp/pkg/auth"
)

func TestCrossOriginRequestsChangeNothing(t *testing.T) {
	d := newWorkoutDB(t)
	owner, version, _ := d.plan()
	id := d.started(owner, version).ID
	unconfirmed := d.adult(false)
	starter := d.adult(true)
	session := func(action string) string { return sessionsPath + "/" + id + "/" + action }
	writes := []struct {
		name, method, target, user, body string
		handler                          http.HandlerFunc
		json                             bool
	}{
		{"start", "POST", sessionsPath, starter, startBody(version, requestID(700)), WorkoutSessions, true},
		{"pause", "POST", session("pause"), owner, `{"revision":1}`, WorkoutSessions, true},
		{"resume", "POST", session("resume"), owner, `{"revision":1}`, WorkoutSessions, true},
		{"advance", "POST", session("advance"), owner, `{"revision":1}`, WorkoutSessions, true},
		{"complete", "POST", session("complete"), owner, `{"revision":1}`, WorkoutSessions, true},
		{"abandon", "POST", session("abandon"), owner, `{"revision":1}`, WorkoutSessions, true},
		{"confirm adult", "POST", "/api/onboarding/adult-confirmation", unconfirmed, confirmBody, onboarding.AdultConfirmation, true},
		{"save profile", "PUT", "/api/onboarding", owner, minorProfile, Onboarding, true},
		{"logout", "POST", "/api/auth/google/logout", owner, "", google.Logout, false},
	}
	state := func() string {
		return d.id(`SELECT concat_ws('|',
			(SELECT string_agg(concat_ws(' ', user_id, status, current_position, revision), ',') FROM workout_sessions),
			(SELECT string_agg(concat_ws(' ', user_id, age_group, adult_confirmed_at), ',' ORDER BY user_id) FROM onboarding_profiles))`)
	}
	before := state()
	refused := []struct {
		name    string
		headers map[string]string
		status  int
		code    string
		jsonly  bool
	}{
		{"same site", map[string]string{"Sec-Fetch-Site": "same-site", "Content-Type": "application/json"}, 403, "cross_origin_request", false},
		{"cross site", map[string]string{"Sec-Fetch-Site": "cross-site", "Content-Type": "application/json"}, 403, "cross_origin_request", false},
		{"foreign Origin", map[string]string{"Origin": "https://evil.example", "Content-Type": "application/json"}, 403, "cross_origin_request", false},
		{"no origin headers", map[string]string{"Content-Type": "application/json"}, 403, "cross_origin_request", false},
		{"no headers at all", nil, 403, "cross_origin_request", false},
		{"form post", map[string]string{"Sec-Fetch-Site": "same-origin", "Content-Type": "application/x-www-form-urlencoded"}, 415, "unsupported_media_type", true},
		{"plain text", map[string]string{"Sec-Fetch-Site": "same-origin", "Content-Type": "text/plain"}, 415, "unsupported_media_type", true},
		{"no type", map[string]string{"Sec-Fetch-Site": "same-origin"}, 415, "unsupported_media_type", true},
	}
	for _, write := range writes {
		for _, c := range refused {
			if c.jsonly && !write.json {
				continue
			}
			request := httptest.NewRequest(write.method, write.target, strings.NewReader(write.body))
			token, err := auth.CreateSession(auth.User{ID: write.user, Email: "user@example.test"})
			if err != nil {
				t.Fatal(err)
			}
			request.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
			for name, value := range c.headers {
				request.Header.Set(name, value)
			}
			response := httptest.NewRecorder()
			write.handler(response, request)
			if response.Code != c.status || !strings.Contains(response.Body.String(), `"`+c.code+`"`) {
				t.Errorf("%s, %s: %d %s", write.name, c.name, response.Code, response.Body)
			}
			if cookies := response.Result().Cookies(); len(cookies) != 0 {
				t.Errorf("%s, %s: set a cookie", write.name, c.name)
			}
		}
	}
	if after := state(); after != before {
		t.Errorf("refused requests changed data:\n%s\n%s", before, after)
	}
}

// What a browser sends from the app itself is accepted.
func TestSameOriginRequestsAreAccepted(t *testing.T) {
	d := newWorkoutDB(t)
	user, version, _ := d.plan()
	id := d.started(user, version).ID
	send := func(handler http.HandlerFunc, method, target, body string, want int) {
		t.Helper()
		request := httptest.NewRequest(method, "https://app.example"+target, strings.NewReader(body))
		token, err := auth.CreateSession(auth.User{ID: user, Email: "user@example.test"})
		if err != nil {
			t.Fatal(err)
		}
		request.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
		request.Header.Set("Sec-Fetch-Site", "same-origin")
		request.Header.Set("Origin", "https://app.example")
		if body != "" {
			request.Header.Set("Content-Type", "application/json; charset=utf-8")
		}
		response := httptest.NewRecorder()
		handler(response, request)
		if response.Code != want {
			t.Errorf("%s %s: %d %s", method, target, response.Code, response.Body)
		}
	}
	send(WorkoutSessions, "POST", sessionsPath+"/"+id+"/abandon", `{"revision":1}`, 200)
	send(onboarding.AdultConfirmation, "POST", "/api/onboarding/adult-confirmation", confirmBody, 200)
	send(Onboarding, "PUT", "/api/onboarding", minorProfile, 200)
	send(google.Logout, "POST", "/api/auth/google/logout", "", 200)
}

// Without Sec-Fetch-Site, as from plain HTTP or an older browser, Origin decides.
func TestOriginAloneIsEnoughForTheConfiguredOrigin(t *testing.T) {
	d := newWorkoutDB(t)
	t.Setenv("APP_URL", "http://app.example")
	t.Setenv("VERCEL_ENV", "")
	token, err := auth.CreateSession(auth.User{ID: d.adult(true), Email: "user@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	for origin, want := range map[string]int{"http://app.example": 200, "https://app.example": 403} {
		request := httptest.NewRequest("POST", "/api/auth/google/logout", nil)
		request.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
		request.Header.Set("Origin", origin)
		response := httptest.NewRecorder()
		google.Logout(response, request)
		if response.Code != want {
			t.Errorf("%s: %d %s", origin, response.Code, response.Body)
		}
	}
}
