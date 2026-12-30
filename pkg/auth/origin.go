package auth

import (
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
)

// SameOrigin reports whether a request that changes something may be accepted.
// Every such handler must check it: SameSite=Lax alone does not stop other
// origins on the same site. It defends against other websites acting through a
// user's browser; it does not authenticate anyone.
//
// Sec-Fetch-Site is used when present; pages cannot set it. Otherwise Origin,
// when present, must be one of the origins in the server's configuration.
// Host, Forwarded and X-Forwarded-* are never consulted.
//
// A request with neither header is refused. Browsers send Origin on the app's
// own POST and PUT requests; other clients are not supported with the cookie.
func SameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site == "same-origin" || site == "none"
	}
	// An absent Origin does not parse, so it is refused here.
	origin, ok := canonicalOrigin(r.Header.Get("Origin"))
	return ok && slices.Contains(trustedOrigins(), origin)
}

// trustedOrigins lists the addresses of the running app. VERCEL_ENV says which
// kind of deployment this is; an unrecognised value trusts nothing.
func trustedOrigins() []string {
	appURL := strings.TrimSuffix(os.Getenv("APP_URL"), "/")
	var configured []string
	// Vercel gives these as host names, without a scheme.
	addHosts := func(names ...string) {
		for _, name := range names {
			if host := os.Getenv(name); host != "" {
				configured = append(configured, "https://"+host)
			}
		}
	}
	switch os.Getenv("VERCEL_ENV") {
	case "production":
		if strings.HasPrefix(appURL, "https://") {
			configured = append(configured, appURL)
		}
		addHosts("VERCEL_PROJECT_PRODUCTION_URL", "VERCEL_URL", "VERCEL_BRANCH_URL")
	case "preview":
		// Not APP_URL: it may name the production site.
		addHosts("VERCEL_URL", "VERCEL_BRANCH_URL")
	case "development", "":
		// Local, or a deployment without Vercel's system variables.
		configured = append(configured, appURL)
	}
	var origins []string
	for _, value := range configured {
		if origin, ok := canonicalOrigin(value); ok {
			origins = append(origins, origin)
		}
	}
	return origins
}

// canonicalOrigin accepts exactly scheme://host or scheme://host:port, for http
// and https, and returns it in lower case with the port always written.
func canonicalOrigin(value string) (string, bool) {
	u, err := url.Parse(value)
	if err != nil || strings.HasSuffix(value, ":") || !strings.EqualFold(u.Scheme+"://"+u.Host, value) {
		return "", false
	}
	port := map[string]string{"http": "80", "https": "443"}[u.Scheme]
	host := strings.ToLower(u.Hostname())
	if port == "" || host == "" {
		return "", false
	}
	if u.Port() != "" {
		port = u.Port()
	}
	return u.Scheme + "://" + net.JoinHostPort(host, port), true
}

// JSONBody reports whether the body is declared as JSON. Another origin cannot
// send that type without a preflight request, which no handler here allows.
func JSONBody(r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mediaType == "application/json"
}
