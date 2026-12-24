package util

import "testing"

func TestAllowedOrigins(t *testing.T) {
	own := "https://admin.mishrashardendu22.dev,https://mishrashardendu22.dev"
	for configured, want := range map[string]string{
		"*":                                     "*",
		"":                                      own,
		"https://a.example, https://b.example ": "https://a.example,https://b.example," + own,
		"https://admin.mishrashardendu22.dev,http://localhost:5173": "https://admin.mishrashardendu22.dev,http://localhost:5173,https://mishrashardendu22.dev",
	} {
		if got := AllowedOrigins(configured); got != want {
			t.Errorf("AllowedOrigins(%q) = %q, want %q", configured, got, want)
		}
	}
}
