package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/agnisys/gollmiver"
	"github.com/agnisys/gollmiver/config"
	"github.com/agnisys/gollmiver/probe"
)

func newChat(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "chat [prompt]",
		Short: "Send a prompt (or stdin) and print the reply",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := newProvider(v)
			if err != nil {
				return err
			}
			prompt := strings.Join(args, " ")
			if prompt == "" {
				b, err := io.ReadAll(cmd.InOrStdin())
				if err != nil {
					return err
				}
				prompt = strings.TrimSpace(string(b))
			}
			if prompt == "" {
				return errors.New("no prompt: pass one as arguments or on stdin")
			}
			req, err := chatRequest(cmd, prompt)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()
			return runChat(ctx, cmd, p, req)
		},
	}
	f := cmd.Flags()
	f.StringP("system", "s", "", "system prompt")
	f.Float64("temperature", 0, "sampling temperature (sent only if set)")
	f.Int("max-tokens", 0, "maximum output tokens (sent only if set)")
	f.String("effort", "", "reasoning effort, e.g. none, low, high")
	f.Bool("no-stream", false, "wait for the whole reply")
	f.Bool("json", false, "print the full response, wire report included, as JSON")
	f.Bool("reasoning", false, "also print streamed reasoning, to stderr")
	return cmd
}

func chatRequest(cmd *cobra.Command, prompt string) (gollmiver.Request, error) {
	f := cmd.Flags()
	var req gollmiver.Request
	if s, _ := f.GetString("system"); s != "" {
		req.Messages = append(req.Messages, gollmiver.System(s))
	}
	req.Messages = append(req.Messages, gollmiver.User(prompt))
	if f.Changed("temperature") {
		t, _ := f.GetFloat64("temperature")
		req.Temperature = new(t)
	}
	if f.Changed("max-tokens") {
		n, _ := f.GetInt("max-tokens")
		req.MaxTokens = new(n)
	}
	if e, _ := f.GetString("effort"); e != "" {
		req.Reasoning = &gollmiver.ReasoningConfig{Effort: e}
	}
	return req, nil
}

func runChat(ctx context.Context, cmd *cobra.Command, p gollmiver.Provider, req gollmiver.Request) error {
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	asJSON, _ := cmd.Flags().GetBool("json")
	noStream, _ := cmd.Flags().GetBool("no-stream")
	showReasoning, _ := cmd.Flags().GetBool("reasoning")

	var r *gollmiver.Response
	var err error
	if noStream || asJSON {
		r, err = p.Complete(ctx, req)
	} else {
		printed := false
		for c, e := range p.Stream(ctx, req) {
			if e != nil {
				err = e
				break
			}
			if showReasoning && c.Reasoning != "" {
				fmt.Fprint(errOut, c.Reasoning)
			}
			if c.Text != "" {
				fmt.Fprint(out, c.Text)
				printed = true
			}
			if c.Response != nil {
				r = c.Response
			}
		}
		if printed {
			fmt.Fprintln(out)
		}
	}
	if err != nil {
		return explain(err)
	}
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{
			"text": r.Text(), "tool_calls": r.Message.ToolCalls(), "finish_reason": r.FinishReason,
			"model": r.Model, "usage": r.Usage, "wire": r.Wire,
		})
	}
	if noStream {
		fmt.Fprintln(out, r.Text())
	}
	return nil
}

// explain adds the provider's details to an error.
func explain(err error) error {
	var e *gollmiver.Error
	if errors.As(err, &e) && e.Class() != gollmiver.ClassInvalid && e.Class() != gollmiver.ClassUnknown {
		return fmt.Errorf("%w (%s)", err, e.Class())
	}
	return err
}

func newPing(v *viper.Viper) *cobra.Command {
	return &cobra.Command{
		Use:   "ping [provider]",
		Short: "Check that a provider answers and accepts the key",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				v.Set("provider", args[0])
			}
			p, err := newProvider(v)
			if err != nil {
				return err
			}
			if err := probe.Reachable(cmd.Context(), p); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s: reachable\n", p.Name())
			return nil
		},
	}
}

func newProbe(v *viper.Viper) *cobra.Command {
	return &cobra.Command{
		Use:   "probe [provider]",
		Short: "Check what a provider really supports (sends several requests)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				v.Set("provider", args[0])
			}
			p, err := newProvider(v)
			if err != nil {
				return err
			}
			declared := p.Capabilities()
			results := probe.Run(cmd.Context(), p, probe.Builtin()...)
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "PROBE\tDECLARED\tOBSERVED\tDETAIL")
			for _, r := range results {
				fmt.Fprintf(w, "%s\t%v\t%v\t%s\n", r.Probe, declaredFor(declared, r.Probe), r.Supported, oneLine(r.Detail))
			}
			return w.Flush()
		},
	}
}

func declaredFor(c gollmiver.Capabilities, probeName string) any {
	switch probeName {
	case "streaming":
		return c.Streaming
	case "tools":
		return c.Tools
	case "structured_output":
		return c.StructuredOutput
	case "seed":
		return c.Seed
	case "vision":
		return c.Vision
	}
	return "?"
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 80 {
		s = s[:77] + "..."
	}
	return s
}

func newSpec(v *viper.Viper) *cobra.Command {
	return &cobra.Command{
		Use:   "spec",
		Short: "Show how the model matrix resolves for a driver and model",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := providerConfig(v)
			if err != nil {
				return err
			}
			s, err := gollmiver.Spec(cfg.Driver, cfg.Model, cfg.Matrix)
			if err != nil {
				return err
			}
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(s)
		},
	}
}

func newProviders() *cobra.Command {
	return &cobra.Command{
		Use:   "providers",
		Short: "List configured providers and available drivers",
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			c, err := config.Load()
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "Configured in %s:\n", config.Dir())
			if len(c.Names()) == 0 {
				fmt.Fprintln(out, "  (none)")
			}
			for _, n := range c.Names() {
				p := c.Providers[n]
				fmt.Fprintf(out, "  %-20s %s %s\n", n, p.Driver, p.Model)
			}
			fmt.Fprintf(out, "Drivers: %s\n", strings.Join(gollmiver.Drivers(), ", "))
			return nil
		},
	}
}
