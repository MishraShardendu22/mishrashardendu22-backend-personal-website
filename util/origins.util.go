package util

import (
	"slices"
	"strings"
)

// firstPartyOrigins are the owner's own sites. They are always allowed, so
// moving a site to a new domain cannot lock its login out of the API again.
var firstPartyOrigins = []string{
	"https://admin.mishrashardendu22.dev",
	"https://mishrashardendu22.dev",
}

// AllowedOrigins adds the first-party sites to the configured CORS list.
func AllowedOrigins(configured string) string {
	configured = strings.TrimSpace(configured)
	if configured == "*" {
		return configured
	}
	var out []string
	for _, o := range append(strings.Split(configured, ","), firstPartyOrigins...) {
		o = strings.TrimSpace(o)
		if o != "" && !slices.Contains(out, o) {
			out = append(out, o)
		}
	}
	return strings.Join(out, ",")
}
