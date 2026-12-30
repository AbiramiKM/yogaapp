package auth

import (
	"net/http/httptest"
	"slices"
	"testing"
)

// configure sets every variable the check reads, so the machine's own settings
// do not leak into a test.
func configure(t *testing.T, env map[string]string) {
	for _, name := range []string{"APP_URL", "VERCEL_ENV", "VERCEL_URL", "VERCEL_BRANCH_URL", "VERCEL_PROJECT_PRODUCTION_URL"} {
		t.Setenv(name, env[name])
	}
}

func accepts(headers map[string]string) bool {
	r := httptest.NewRequest("POST", "http://127.0.0.1:40000/api/x", nil)
	for name, value := range headers {
		r.Header.Set(name, value)
	}
	return SameOrigin(r)
}

func TestSameOriginFetchMetadata(t *testing.T) {
	configure(t, map[string]string{"APP_URL": "https://app.example"})
	for site, want := range map[string]bool{"same-origin": true, "none": true, "same-site": false, "cross-site": false, "nonsense": false} {
		// The header decides, whatever Origin says.
		for _, origin := range []string{"https://app.example", "https://evil.example"} {
			if got := accepts(map[string]string{"Sec-Fetch-Site": site, "Origin": origin}); got != want {
				t.Errorf("%s from %s: %v, want %v", site, origin, got, want)
			}
		}
	}
}

func TestSameOriginComparesWholeOrigin(t *testing.T) {
	for _, c := range []struct {
		appURL, origin string
		want           bool
	}{
		{"https://app.example", "https://app.example", true},
		{"https://app.example/", "https://app.example", true},
		{"https://app.example", "HTTPS://APP.example", true},
		// Default ports.
		{"https://app.example", "https://app.example:443", true},
		{"https://app.example:443", "https://app.example", true},
		{"http://app.example", "http://app.example:80", true},
		{"http://app.example:80", "http://app.example", true},
		// Explicit ports.
		{"http://localhost:3000", "http://localhost:3000", true},
		{"http://localhost:3000", "http://localhost:3001", false},
		{"http://localhost:3000", "http://localhost", false},
		{"https://app.example", "https://app.example:8443", false},
		{"https://app.example", "https://app.example:80", false},
		{"http://[::1]:3000", "http://[::1]:3000", true},
		// Scheme mismatches.
		{"https://app.example", "http://app.example", false},
		{"http://app.example", "https://app.example", false},
		{"https://app.example", "http://app.example:443", false},
		{"https://app.example", "ftp://app.example", false},
		// Other hosts and malformed values.
		{"http://localhost:3000", "http://127.0.0.1:3000", false},
		{"https://app.example", "https://x.app.example", false},
		{"https://app.example", "https://app.example.evil.example", false},
		{"https://app.example", "https://app.example.", false},
		{"https://app.example", "https://evil.example@app.example", false},
		{"https://app.example", "https://app.example/", false},
		{"https://app.example", "https://app.example:", false},
		{"https://app.example", "https://app.example, https://evil.example", false},
		{"https://app.example", "app.example", false},
		{"https://app.example", "null", false},
		{"https://app.example", "://", false},
		// Nothing usable configured: refuse.
		{"", "https://app.example", false},
		{"app.example", "https://app.example", false},
	} {
		configure(t, map[string]string{"APP_URL": c.appURL})
		if got := accepts(map[string]string{"Origin": c.origin}); got != c.want {
			t.Errorf("APP_URL %q, Origin %q: %v, want %v", c.appURL, c.origin, got, c.want)
		}
	}
}

func TestSameOriginIgnoresHostHeaders(t *testing.T) {
	configure(t, map[string]string{"APP_URL": "https://app.example"})
	for _, headers := range []map[string]string{
		{"Origin": "https://evil.example", "X-Forwarded-Host": "evil.example"},
		{"Origin": "https://evil.example", "X-Forwarded-Host": "evil.example", "X-Forwarded-Proto": "https"},
		{"Origin": "https://evil.example", "Forwarded": "host=evil.example;proto=https"},
		// Even the handler's own Host is not a reason to accept.
		{"Origin": "http://127.0.0.1:40000"},
	} {
		if accepts(headers) {
			t.Errorf("accepted %v", headers)
		}
	}
	if !accepts(map[string]string{"Origin": "https://app.example", "X-Forwarded-Host": "evil.example"}) {
		t.Error("a forged header refused the app's own origin")
	}
}

func TestSameOriginByEnvironment(t *testing.T) {
	env := map[string]string{
		"APP_URL":                       "https://app.example",
		"VERCEL_URL":                    "app-abc123-team.vercel.app",
		"VERCEL_BRANCH_URL":             "app-git-x-team.vercel.app",
		"VERCEL_PROJECT_PRODUCTION_URL": "www.example",
	}
	const appURL, deployment, branch, production = "https://app.example", "https://app-abc123-team.vercel.app",
		"https://app-git-x-team.vercel.app", "https://www.example"
	// Never trusted anywhere: other Vercel apps and look-alikes.
	others := []string{"https://evil.vercel.app", "https://vercel.app", "https://x.app-abc123-team.vercel.app",
		"https://app-abc123-team.vercel.app.evil.example", "http://app-abc123-team.vercel.app", "http://www.example"}
	for environment, trusted := range map[string][]string{
		"production":  {appURL, deployment, branch, production},
		"preview":     {deployment, branch},
		"development": {appURL},
		"":            {appURL},
		"staging":     {},
		"Production":  {},
	} {
		env["VERCEL_ENV"] = environment
		configure(t, env)
		for _, origin := range append([]string{appURL, deployment, branch, production}, others...) {
			if got, want := accepts(map[string]string{"Origin": origin}), slices.Contains(trusted, origin); got != want {
				t.Errorf("VERCEL_ENV %q, %s: %v, want %v", environment, origin, got, want)
			}
		}
	}
}

func TestSameOriginProductionNeedsHTTPS(t *testing.T) {
	configure(t, map[string]string{"VERCEL_ENV": "production", "APP_URL": "http://app.example"})
	if accepts(map[string]string{"Origin": "http://app.example"}) {
		t.Error("production trusted a plain HTTP APP_URL")
	}
}

func TestSameOriginMalformedConfiguration(t *testing.T) {
	const good = "https://app.example"
	for _, value := range []string{"", " ", good + " ", good + "/path", good + "?q=1", good + "#f", good + "//",
		"https://user@app.example", "https://app.example:", "https://app.example:abc", "app.example",
		"//app.example", "ftp://app.example", "https://", "https://*.example", good + "," + good} {
		configure(t, map[string]string{"APP_URL": value})
		if accepts(map[string]string{"Origin": good}) {
			t.Errorf("APP_URL %q trusted %s", value, good)
		}
	}
	// A Vercel host must be a bare host; one bad value leaves the others working.
	for _, host := range []string{"https://app.example", "app.example/path", "user@app.example", "app.example:"} {
		configure(t, map[string]string{"VERCEL_ENV": "preview", "VERCEL_URL": host, "VERCEL_BRANCH_URL": "b.example"})
		if accepts(map[string]string{"Origin": good}) || !accepts(map[string]string{"Origin": "https://b.example"}) {
			t.Errorf("VERCEL_URL %q", host)
		}
	}
}

func TestSameOriginMissingHeaders(t *testing.T) {
	for _, appURL := range []string{"", "https://app.example"} {
		configure(t, map[string]string{"APP_URL": appURL})
		for _, headers := range []map[string]string{
			nil,
			{"Origin": "", "Sec-Fetch-Site": ""},
			{"Referer": "https://app.example/", "X-Forwarded-Host": "app.example"},
		} {
			if accepts(headers) {
				t.Errorf("APP_URL %q: accepted %v without Origin or Sec-Fetch-Site", appURL, headers)
			}
		}
		// Fetch metadata is enough on its own.
		if !accepts(map[string]string{"Sec-Fetch-Site": "same-origin"}) {
			t.Error("refused a same-origin request without Origin")
		}
	}
}

func TestJSONBody(t *testing.T) {
	for value, want := range map[string]bool{
		"application/json": true, "application/json; charset=utf-8": true, "Application/JSON": true,
		"": false, "text/plain": false, "application/x-www-form-urlencoded": false,
		"multipart/form-data; boundary=x": false, "text/plain; x=application/json": false,
		"application/json, text/plain": false,
	} {
		r := httptest.NewRequest("POST", "/", nil)
		r.Header.Set("Content-Type", value)
		if got := JSONBody(r); got != want {
			t.Errorf("%q: %v, want %v", value, got, want)
		}
	}
}
