package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseImages(t *testing.T) {
	tests := []struct {
		in      string
		want    []Image
		wantErr bool
	}{
		{in: "api=ghcr.io/holos-run/onyx-app", want: []Image{{"api", "ghcr.io/holos-run/onyx-app"}}},
		{
			in:   " api=ghcr.io/holos-run/onyx-app , web=ghcr.io/holos-run/onyx-web ,",
			want: []Image{{"api", "ghcr.io/holos-run/onyx-app"}, {"web", "ghcr.io/holos-run/onyx-web"}},
		},
		{in: "", want: nil},
		{in: "ghcr.io/holos-run/onyx-app", wantErr: true},
		{in: "api=", wantErr: true},
		{in: "api=ghcr.io/holos-run/onyx-app:latest", wantErr: true},
		{in: "api=a/b,api=c/d", wantErr: true},
	}
	for _, tt := range tests {
		got, err := parseImages(tt.in)
		if (err != nil) != tt.wantErr {
			t.Errorf("parseImages(%q) error = %v, want error %v", tt.in, err, tt.wantErr)
			continue
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("parseImages(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestParseConfig(t *testing.T) {
	env := map[string]string{
		"PR_PREVIEWS_MODE":               "poll",
		"PR_PREVIEWS_API_URL":            "https://api.example.com",
		"PR_PREVIEWS_PROJECT":            "onyx",
		"PR_PREVIEWS_KIND":               "onyx-preview",
		"PR_PREVIEWS_LAYERS":             "onyx-data, onyx-search",
		"PR_PREVIEWS_TOKEN_URL":          "https://sso.example.com/token",
		"PR_PREVIEWS_CLIENT_ID":          "pr-previews",
		"PR_PREVIEWS_CLIENT_SECRET_FILE": "/secrets/client-secret",
		"PR_PREVIEWS_APP_ID":             "12",
		"PR_PREVIEWS_INSTALLATION_ID":    "34",
		"PR_PREVIEWS_PRIVATE_KEY_FILE":   "/secrets/key.pem",
		"PR_PREVIEWS_AUTHORS":            "holos-agent[bot]",
		"PR_PREVIEWS_POLL_INTERVAL":      "2m",
	}
	getenv := func(k string) string { return env[k] }

	c, err := parseConfig([]string{"-max-previews", "5"}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != ModePoll || c.PollInterval != 2*time.Minute || c.MaxPreviews != 5 || c.Label != "preview" {
		t.Errorf("config = %+v", c)
	}
	if !slices.Equal(c.Layers, []string{"onyx-data", "onyx-search"}) || !slices.Equal(c.Authors, []string{"holos-agent[bot]"}) {
		t.Errorf("layers %q, authors %q", c.Layers, c.Authors)
	}
	if len(c.Images) != 2 || c.StackImage != "api" {
		t.Errorf("images %v, stack image %q", c.Images, c.StackImage)
	}

	// A flag wins over its variable.
	c, err = parseConfig([]string{"-mode", "poll", "-poll-interval", "30s"}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if c.PollInterval != 30*time.Second {
		t.Errorf("poll interval = %v, want the flag's 30s", c.PollInterval)
	}

	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{name: "webhook mode needs its secret", args: []string{"-mode", "webhook"}, wantErr: "-webhook-secret-file"},
		{name: "unknown mode", args: []string{"-mode", "push"}, wantErr: "not webhook or poll"},
		{name: "stack image not an image", args: []string{"-stack-image", "worker"}, wantErr: "-stack-image"},
		{name: "repository", args: []string{"-repository", "onyx-foss"}, wantErr: "owner/name"},
		{name: "cap", args: []string{"-max-previews", "0"}, wantErr: "-max-previews"},
		{name: "token file and private key", args: []string{"-github-token-file", "/secrets/token", "-bot-login", "x[bot]"}, wantErr: "one or the other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseConfig(tt.args, getenv)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestParseConfigTokenFile(t *testing.T) {
	env := map[string]string{
		"PR_PREVIEWS_MODE":               "poll",
		"PR_PREVIEWS_API_URL":            "https://api.example.com",
		"PR_PREVIEWS_PROJECT":            "onyx",
		"PR_PREVIEWS_KIND":               "onyx-preview",
		"PR_PREVIEWS_TOKEN_URL":          "https://sso.example.com/token",
		"PR_PREVIEWS_CLIENT_ID":          "pr-previews",
		"PR_PREVIEWS_CLIENT_SECRET_FILE": "/secrets/client-secret",
		"PR_PREVIEWS_GITHUB_TOKEN_FILE":  "/secrets/token",
		"PR_PREVIEWS_BOT_LOGIN":          "holos-lifecycle-demo[bot]",
	}
	getenv := func(k string) string { return env[k] }
	c, err := parseConfig(nil, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if c.TokenFile != "/secrets/token" || c.BotLogin != "holos-lifecycle-demo[bot]" || c.PrivateKeyFile != "" {
		t.Errorf("config = %+v", c)
	}

	delete(env, "PR_PREVIEWS_BOT_LOGIN")
	if _, err := parseConfig(nil, getenv); err == nil || !strings.Contains(err.Error(), "-bot-login") {
		t.Errorf("no bot login: error = %v", err)
	}
	delete(env, "PR_PREVIEWS_GITHUB_TOKEN_FILE")
	if _, err := parseConfig(nil, getenv); err == nil || !strings.Contains(err.Error(), "-private-key-file or -github-token-file") {
		t.Errorf("no GitHub credential: error = %v", err)
	}
}
