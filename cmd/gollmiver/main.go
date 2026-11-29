// Command gollmiver talks to LLM providers from the terminal: chat with a
// model, check that a provider is reachable, probe what it supports, and
// see how gollmiver's model matrix resolves.
//
//	gollmiver chat -p work-openai "Hello"
//	gollmiver chat --driver anthropic --model claude-haiku-5-5 "Hello"
//	echo "Summarize this" | gollmiver chat -p local
//	gollmiver ping work-openai
//	gollmiver probe work-openai
//	gollmiver spec --driver openai --model gpt-5.4-mini
//
// Named providers come from $XDG_CONFIG_HOME/gollmiver/config.toml (see the
// config package). Flags can also be set as GOLLMIVER_<FLAG> environment
// variables, e.g. GOLLMIVER_PROVIDER.
package main

import (
	"fmt"
	"os"
)

func main() {
	if err := newRoot().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
