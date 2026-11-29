package main

import (
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/config"
	_ "github.com/agnisys/gollmiver/provider/anthropic"
	_ "github.com/agnisys/gollmiver/provider/gemini"
	_ "github.com/agnisys/gollmiver/provider/moonshot"
	_ "github.com/agnisys/gollmiver/provider/ollama"
	_ "github.com/agnisys/gollmiver/provider/openai"
	_ "github.com/agnisys/gollmiver/provider/openaicompat"
	_ "github.com/agnisys/gollmiver/provider/openrouter"
	_ "github.com/agnisys/gollmiver/provider/vllm"
	"github.com/agnisys/gollmiver/retry"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func newRoot() *cobra.Command {
	v := viper.New()
	v.SetEnvPrefix("GOLLMIVER")
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	v.AutomaticEnv()

	root := &cobra.Command{
		Use:           "gollmiver",
		Short:         "Talk to LLM providers",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	f := root.PersistentFlags()
	f.StringP("provider", "p", "", "named provider from config.toml")
	f.String("driver", "", "driver to use instead of a named provider")
	f.StringP("model", "m", "", "model (overrides the provider's)")
	f.String("base-url", "", "endpoint (overrides the provider's)")
	f.String("api-key-env", "", "environment variable holding the API key")
	f.Bool("fallback", false, "let quirks adjust requests the provider would reject")
	f.Bool("retry", false, "retry rate limits, overload and network errors")
	f.Bool("quiet", false, "hide warnings")
	_ = v.BindPFlags(f)

	root.AddCommand(newChat(v), newPing(v), newProbe(v), newSpec(v), newProviders())
	return root
}

// providerConfig builds the Config from a named provider and the flags.
func providerConfig(v *viper.Viper) (gollmiver.Config, error) {
	var cfg gollmiver.Config
	if name := v.GetString("provider"); name != "" {
		c, err := config.Load()
		if err != nil {
			return cfg, err
		}
		if cfg, err = c.Provider(name); err != nil {
			return cfg, err
		}
	}
	if d := v.GetString("driver"); d != "" {
		cfg.Driver = d
		if cfg.APIKey == "" {
			cfg.APIKey = keyFromEnv(config.KeyEnvs(d, config.Provider{Driver: d}))
		}
	}
	if cfg.Driver == "" {
		return cfg, fmt.Errorf("pick a provider with -p NAME or --driver DRIVER (see `gollmiver providers`)")
	}
	if m := v.GetString("model"); m != "" {
		cfg.Model = m
	}
	if u := v.GetString("base-url"); u != "" {
		cfg.BaseURL = u
	}
	if e := v.GetString("api-key-env"); e != "" {
		cfg.APIKey = os.Getenv(e)
	}
	if v.GetBool("fallback") {
		cfg.Fallback = true
	}
	cfg.Logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	if v.GetBool("quiet") {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	return cfg, nil
}

func newProvider(v *viper.Viper) (gollmiver.Provider, error) {
	cfg, err := providerConfig(v)
	if err != nil {
		return nil, err
	}
	p, err := gollmiver.New(cfg)
	if err != nil {
		return nil, err
	}
	if v.GetBool("retry") {
		p = gollmiver.Wrap(p, retry.New(retry.Policy{}))
	}
	return p, nil
}

func keyFromEnv(names []string) string {
	for _, n := range names {
		if k := os.Getenv(n); k != "" {
			return k
		}
	}
	return ""
}
