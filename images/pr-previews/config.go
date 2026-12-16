package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Modes of learning about pull requests.
const (
	// ModeWebhook takes GitHub's pull_request deliveries, and lists the open
	// pull requests every resync interval to catch a missed delivery.
	ModeWebhook = "webhook"
	// ModePoll lists the open pull requests every poll interval, for a
	// cluster that allows no inbound requests.
	ModePoll = "poll"
)

// Config is the controller's configuration. Each field is a flag, and each
// flag falls back to an environment variable, PR_PREVIEWS_<NAME>. Secrets
// are read from files, never from a flag or a variable's value.
type Config struct {
	Mode           string
	Listen         string
	PollInterval   time.Duration
	ResyncInterval time.Duration
	Workers        int

	// Repository is the fork, owner/name. Only a pull request whose head is
	// a branch of this repository, to BaseBranch, is previewed.
	Repository string
	BaseBranch string
	// Authors are logins whose pull requests are previewed without a
	// permission check, such as the agent's GitHub App bot.
	Authors []string
	// Label is the label a maintainer adds to preview any other pull
	// request of the fork.
	Label string
	// MaxPreviews caps the open previews of the project.
	MaxPreviews int

	// Images are the images a preview runs, by container.
	Images []Image
	// StackImage is the container whose image is the stack's image.
	StackImage string

	APIURL string
	// Project, Kind and Layers are IDs in the Holos API: the stack is
	// projects/<Project>/stacks/pr-<n>, of the kind
	// projects/<Project>/kinds/<Kind>, on projects/<Project>/layers/<layer>.
	Project string
	Kind    string
	Layers  []string

	TokenURL         string
	ClientID         string
	ClientSecretFile string
	Scopes           []string

	// The controller acts on GitHub as the App's installation on the fork,
	// in one of two ways. With AppID, InstallationID and PrivateKeyFile it
	// mints the installation's tokens itself. With TokenFile something else
	// mints them, such as External Secrets' GithubAccessToken generator,
	// and writes the current one to the file; BotLogin then names the App's
	// bot, which an installation token cannot look up.
	AppID             int64
	InstallationID    int64
	PrivateKeyFile    string
	TokenFile         string
	BotLogin          string
	WebhookSecretFile string
}

// Image is an image of a preview: the container that runs it and the
// repository its sha-<head sha> tag is in.
type Image struct {
	Container  string
	Repository string
}

// Ref is the image's reference for a head commit.
func (i Image) Ref(sha string) string {
	return i.Repository + ":sha-" + sha
}

// parseImages reads container=repository,...
func parseImages(v string) ([]Image, error) {
	var out []Image
	seen := map[string]bool{}
	for _, kv := range strings.Split(v, ",") {
		if kv = strings.TrimSpace(kv); kv == "" {
			continue
		}
		c, r, ok := strings.Cut(kv, "=")
		if !ok || c == "" || r == "" || strings.ContainsAny(r, ":@ ") {
			return nil, fmt.Errorf("%q is not container=repository", kv)
		}
		if seen[c] {
			return nil, fmt.Errorf("container %q is named twice", c)
		}
		seen[c] = true
		out = append(out, Image{Container: c, Repository: r})
	}
	return out, nil
}

// splitList reads a comma-separated list, dropping empty entries.
func splitList(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// envName is the environment variable a flag falls back to.
func envName(flagName string) string {
	return "PR_PREVIEWS_" + strings.ToUpper(strings.ReplaceAll(flagName, "-", "_"))
}

// parseConfig reads the flags in args, after setting each flag's default
// from its environment variable, if set.
func parseConfig(args []string, getenv func(string) string) (*Config, error) {
	fs := flag.NewFlagSet("pr-previews", flag.ContinueOnError)
	c := &Config{}
	var authors, images, layers, scopes string

	fs.StringVar(&c.Mode, "mode", ModeWebhook, "how pull requests are found: webhook or poll")
	fs.StringVar(&c.Listen, "listen", ":8080", "address of the webhook, /healthz and /readyz")
	fs.DurationVar(&c.PollInterval, "poll-interval", time.Minute, "how often poll mode lists the open pull requests")
	fs.DurationVar(&c.ResyncInterval, "resync-interval", 30*time.Minute, "how often webhook mode lists the open pull requests and previews")
	fs.IntVar(&c.Workers, "workers", 3, "pull requests reconciled at once")

	fs.StringVar(&c.Repository, "repository", "holos-run/onyx-foss", "the fork, owner/name")
	fs.StringVar(&c.BaseBranch, "base-branch", "holos", "the base branch of a previewed pull request")
	fs.StringVar(&authors, "authors", "", "comma-separated logins previewed without a permission check")
	fs.StringVar(&c.Label, "label", "preview", "the label that previews any pull request of the fork")
	fs.IntVar(&c.MaxPreviews, "max-previews", 3, "the most open previews")

	fs.StringVar(&images, "images", "api=ghcr.io/holos-run/onyx-app,web=ghcr.io/holos-run/onyx-web", "comma-separated container=repository; each needs a sha-<head sha> tag")
	fs.StringVar(&c.StackImage, "stack-image", "api", "the container of -images whose image is the stack's image")

	fs.StringVar(&c.APIURL, "api-url", "", "the Holos API's base URL")
	fs.StringVar(&c.Project, "project", "", "the Holos API project of the previews")
	fs.StringVar(&c.Kind, "kind", "", "the stack kind of a preview, an ID in the project")
	fs.StringVar(&layers, "layers", "", "comma-separated layer IDs of a preview, lowest first")

	fs.StringVar(&c.TokenURL, "token-url", "", "the OIDC token endpoint of the controller's client")
	fs.StringVar(&c.ClientID, "client-id", "", "the controller's OIDC client ID")
	fs.StringVar(&c.ClientSecretFile, "client-secret-file", "", "file holding the client's secret")
	fs.StringVar(&scopes, "scopes", "", "comma-separated scopes to ask for")

	fs.Int64Var(&c.AppID, "app-id", 0, "the GitHub App's ID")
	fs.Int64Var(&c.InstallationID, "installation-id", 0, "the GitHub App's installation ID on the fork")
	fs.StringVar(&c.PrivateKeyFile, "private-key-file", "", "file holding the GitHub App's private key")
	fs.StringVar(&c.TokenFile, "github-token-file", "", "file holding an installation token of the GitHub App, read for every request; in place of -app-id, -installation-id and -private-key-file")
	fs.StringVar(&c.BotLogin, "bot-login", "", "the GitHub App's bot, <slug>[bot], whose comments are the controller's own; required with -github-token-file")
	fs.StringVar(&c.WebhookSecretFile, "webhook-secret-file", "", "file holding the webhook's secret; webhook mode only")

	var envErr error
	fs.VisitAll(func(f *flag.Flag) {
		if v := getenv(envName(f.Name)); v != "" {
			if err := f.Value.Set(v); err != nil {
				envErr = errors.Join(envErr, fmt.Errorf("%s: %w", envName(f.Name), err))
			}
		}
	})
	if envErr != nil {
		return nil, envErr
	}
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("unexpected arguments: %q", fs.Args())
	}

	c.Authors = splitList(authors)
	c.Layers = splitList(layers)
	c.Scopes = splitList(scopes)
	var err error
	if c.Images, err = parseImages(images); err != nil {
		return nil, fmt.Errorf("-images: %w", err)
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) validate() error {
	var errs []error
	switch c.Mode {
	case ModeWebhook:
		if c.WebhookSecretFile == "" {
			errs = append(errs, errors.New("-webhook-secret-file is required in webhook mode"))
		}
	case ModePoll:
	default:
		errs = append(errs, fmt.Errorf("-mode %q is not webhook or poll", c.Mode))
	}
	if owner, name, ok := strings.Cut(c.Repository, "/"); !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		errs = append(errs, fmt.Errorf("-repository %q is not owner/name", c.Repository))
	}
	if len(c.Images) == 0 {
		errs = append(errs, errors.New("-images names no image"))
	}
	found := false
	for _, i := range c.Images {
		found = found || i.Container == c.StackImage
	}
	if !found {
		errs = append(errs, fmt.Errorf("-stack-image %q is not a container of -images", c.StackImage))
	}
	if c.PollInterval <= 0 || c.ResyncInterval <= 0 {
		errs = append(errs, errors.New("-poll-interval and -resync-interval must be positive"))
	}
	if c.Workers < 1 {
		errs = append(errs, errors.New("-workers must be at least 1"))
	}
	if c.MaxPreviews < 1 {
		errs = append(errs, errors.New("-max-previews must be at least 1"))
	}
	required := []struct{ name, value string }{
		{"-api-url", c.APIURL},
		{"-project", c.Project},
		{"-kind", c.Kind},
		{"-token-url", c.TokenURL},
		{"-client-id", c.ClientID},
		{"-client-secret-file", c.ClientSecretFile},
	}
	for _, r := range required {
		if r.value == "" {
			errs = append(errs, fmt.Errorf("%s is required", r.name))
		}
	}
	if c.TokenFile != "" {
		if c.AppID != 0 || c.InstallationID != 0 || c.PrivateKeyFile != "" {
			errs = append(errs, errors.New("-github-token-file is in place of -app-id, -installation-id and -private-key-file: give one or the other"))
		}
		if c.BotLogin == "" {
			errs = append(errs, errors.New("-bot-login is required with -github-token-file"))
		}
	} else {
		if c.PrivateKeyFile == "" {
			errs = append(errs, errors.New("-private-key-file or -github-token-file is required"))
		}
		if c.AppID == 0 || c.InstallationID == 0 {
			errs = append(errs, errors.New("-app-id and -installation-id are required with -private-key-file"))
		}
	}
	return errors.Join(errs...)
}

// readSecret reads a secret from a file, trimming surrounding space.
func readSecret(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading secret: %w", err)
	}
	s := []byte(strings.TrimSpace(string(b)))
	if len(s) == 0 {
		return nil, fmt.Errorf("secret file %s is empty", path)
	}
	return s, nil
}

// stackID is the stack ID of pull request n.
func stackID(n int) string {
	return "pr-" + strconv.Itoa(n)
}
