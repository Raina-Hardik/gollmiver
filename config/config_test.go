package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/agnisys/gollmiver"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "config.toml", `
[providers.work-openai]
driver = "openai"
model = "gpt-5.4-mini"
api_key_env = "WORK_KEY"
fallback = true

[providers.local]
driver = "ollama"
base_url = "http://localhost:11435/v1"
[providers.local.options]
headers = { X-Trace = "1" }
`)
	write(t, dir, "matrix.toml", `[openai."gpt-5.4*"]`+"\nvision = false\n")
	c, err := LoadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"WORK_KEY": "explicit-env", "WORK_OPENAI_API_KEY": "by-name", "OPENAI_API_KEY": "by-driver", "OLLAMA_API_KEY": ""}
	c.getenv = func(k string) string { return env[k] }

	if !slices.Equal(c.Names(), []string{"local", "work-openai"}) {
		t.Errorf("names = %v", c.Names())
	}
	cfg, err := c.Provider("work-openai")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Driver != "openai" || cfg.Name != "work-openai" || cfg.APIKey != "explicit-env" || !cfg.Fallback || cfg.Matrix == nil {
		t.Errorf("cfg = %+v", cfg)
	}
	delete(env, "WORK_KEY")
	if cfg, _ := c.Provider("work-openai"); cfg.APIKey != "by-name" {
		t.Errorf("name-based key = %q", cfg.APIKey)
	}
	delete(env, "WORK_OPENAI_API_KEY")
	if cfg, _ := c.Provider("work-openai"); cfg.APIKey != "by-driver" {
		t.Errorf("driver-based key = %q", cfg.APIKey)
	}
	local, _ := c.Provider("local")
	if local.APIKey != "" || local.BaseURL != "http://localhost:11435/v1" || local.Options["headers"] == nil {
		t.Errorf("local = %+v", local)
	}
	s, _ := gollmiver.Spec("openai", "gpt-5.4-mini", cfg.Matrix)
	if s.Vision {
		t.Error("matrix.toml override not applied")
	}
}

func TestMissingDirIsEmpty(t *testing.T) {
	c, err := LoadDir(filepath.Join(t.TempDir(), "nope"))
	if err != nil || len(c.Names()) != 0 {
		t.Errorf("c = %+v, err = %v", c, err)
	}
	if _, err := c.Provider("x"); err == nil {
		t.Error("want error for an unknown provider")
	}
}

func TestErrors(t *testing.T) {
	for name, body := range map[string]string{
		"no driver":   "[providers.x]\nmodel = \"m\"\n",
		"unknown key": "[providers.x]\ndriver = \"openai\"\napi_key = \"sk-in-file\"\n",
		"bad toml":    "[providers.x\n",
	} {
		dir := t.TempDir()
		write(t, dir, "config.toml", body)
		if _, err := LoadDir(dir); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestKeyEnvs(t *testing.T) {
	got := KeyEnvs("my.gemini", Provider{Driver: "gemini"})
	want := []string{"MY_GEMINI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY"}
	if !slices.Equal(got, want) {
		t.Errorf("KeyEnvs = %v", got)
	}
}
