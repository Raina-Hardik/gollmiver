// Package config loads named provider instances from a TOML file, so code
// and tools can say "use work-openai" instead of wiring a Config by hand.
//
// The files live in $XDG_CONFIG_HOME/gollmiver (see Dir):
//
//	# config.toml
//	[providers.work-openai]
//	driver = "openai"
//	model = "gpt-5.4-mini"
//	api_key_env = "WORK_OPENAI_KEY" # optional
//
//	[providers.local]
//	driver = "ollama"
//	base_url = "http://localhost:11435/v1"
//	model = "llama3.3"
//
// An optional matrix.toml next to it overrides model specs for every
// provider loaded from the directory, in gollmiver.Matrix format.
//
// API keys are never read from the file. A provider's key comes from the
// first set environment variable of: api_key_env, <NAME>_API_KEY,
// <DRIVER>_API_KEY (names upper-cased, other characters as "_"). An
// explicit Config.APIKey set by the caller after loading wins over all.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/adrg/xdg"

	"github.com/agnisys/gollmiver"
)

// Provider is one named provider instance in config.toml.
type Provider struct {
	Driver    string         `toml:"driver"`
	Model     string         `toml:"model"`
	BaseURL   string         `toml:"base_url"`
	APIKeyEnv string         `toml:"api_key_env"`
	Fallback  bool           `toml:"fallback"`
	Options   map[string]any `toml:"options"`
}

// Config is a loaded configuration directory.
type Config struct {
	Providers map[string]Provider `toml:"providers"`

	matrix *gollmiver.Matrix
	getenv func(string) string
}

// Dir is where the files are read from: $XDG_CONFIG_HOME/gollmiver.
func Dir() string { return filepath.Join(xdg.ConfigHome, "gollmiver") }

// Load reads Dir(). A missing directory or config.toml gives an empty
// Config, not an error.
func Load() (*Config, error) { return LoadDir(Dir()) }

// LoadDir reads config.toml and matrix.toml from dir.
func LoadDir(dir string) (*Config, error) {
	c := &Config{Providers: map[string]Provider{}, getenv: os.Getenv}
	data, err := os.ReadFile(filepath.Join(dir, "config.toml"))
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		md, err := toml.Decode(string(data), c)
		if err != nil {
			return nil, fmt.Errorf("config: %s: %w", filepath.Join(dir, "config.toml"), err)
		}
		if und := md.Undecoded(); len(und) > 0 && !strings.Contains(und[0].String(), ".options") {
			return nil, fmt.Errorf("config: %s: unknown key %q", filepath.Join(dir, "config.toml"), und[0].String())
		}
	}
	data, err = os.ReadFile(filepath.Join(dir, "matrix.toml"))
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if c.matrix, err = gollmiver.ParseMatrix(data); err != nil {
			return nil, fmt.Errorf("config: %s: %w", filepath.Join(dir, "matrix.toml"), err)
		}
	}
	for name, p := range c.Providers {
		if p.Driver == "" {
			return nil, fmt.Errorf("config: provider %q has no driver", name)
		}
	}
	return c, nil
}

// Names returns the configured provider names, sorted.
func (c *Config) Names() []string {
	out := make([]string, 0, len(c.Providers))
	for n := range c.Providers {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// Provider returns the gollmiver.Config for a named provider, with its API
// key resolved from the environment.
func (c *Config) Provider(name string) (gollmiver.Config, error) {
	p, ok := c.Providers[name]
	if !ok {
		return gollmiver.Config{}, fmt.Errorf("config: no provider %q (have %v)", name, c.Names())
	}
	cfg := gollmiver.Config{
		Driver:   p.Driver,
		Name:     name,
		BaseURL:  p.BaseURL,
		Model:    p.Model,
		Fallback: p.Fallback,
		Options:  p.Options,
		Matrix:   c.matrix,
		Logger:   slog.Default(),
	}
	getenv := c.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	for _, env := range KeyEnvs(name, p) {
		if v := getenv(env); v != "" {
			cfg.APIKey = v
			break
		}
	}
	return cfg, nil
}

// New builds the named provider. Its driver must be imported.
func (c *Config) New(name string) (gollmiver.Provider, error) {
	cfg, err := c.Provider(name)
	if err != nil {
		return nil, err
	}
	return gollmiver.New(cfg)
}

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]+`)

// KeyEnvs lists the environment variables checked for a provider's key,
// in order.
func KeyEnvs(name string, p Provider) []string {
	upper := func(s string) string { return strings.ToUpper(nonAlnum.ReplaceAllString(s, "_")) }
	var out []string
	add := func(s string) {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	add(p.APIKeyEnv)
	add(upper(name) + "_API_KEY")
	add(upper(p.Driver) + "_API_KEY")
	if p.Driver == "gemini" {
		add("GOOGLE_API_KEY")
	}
	return out
}
