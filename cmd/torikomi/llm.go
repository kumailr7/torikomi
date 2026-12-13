package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/charmbracelet/huh"

	"torikomi/internal/llm"
)

const llmUsage = `usage: torikomi llm <command>

  list                         every provider, where its key comes from, and which is active
  set PROVIDER [--model M] [--base-url URL]
                               save a key (prompted, hidden, or piped on stdin) and make it active
  use PROVIDER [--model M]     switch the active provider
  remove PROVIDER              delete the saved key
  test                         send one tiny request to the active provider

Keys are read from the provider's environment variable first (for example
OPENAI_API_KEY), then from ~/.torikomi/llm.json (mode 0600). Keys are never
accepted as command-line arguments, so they stay out of shell history.
Only masked metadata (resource types, risk tiers, counts) is ever sent.
Providers: ` // + llm.IDs()

// splitFlags lets flags come before or after the positional arguments, as in
// `llm set openai --model gpt-4.1`.
func splitFlags(args []string) (pos []string, model, baseURL string, err error) {
	fs := flag.NewFlagSet("llm", flag.ContinueOnError)
	fs.StringVar(&model, "model", "", "")
	fs.StringVar(&baseURL, "base-url", "", "")
	fs.SetOutput(io.Discard)
	for len(args) > 0 {
		if err = fs.Parse(args); err != nil {
			return
		}
		args = fs.Args()
		if len(args) > 0 {
			pos = append(pos, args[0])
			args = args[1:]
		}
	}
	return
}

func llmCmd(ctx context.Context, args []string, model, baseURL string) error {
	if len(args) == 0 {
		fmt.Print(llmUsage + llm.IDs() + "\n")
		return nil
	}
	pos, m2, b2, err := splitFlags(args)
	if err != nil {
		return err
	}
	if m2 != "" {
		model = m2
	}
	if b2 != "" {
		baseURL = b2
	}
	sub, rest := pos[0], pos[1:]
	switch sub {
	case "list":
		for _, s := range llm.List() {
			mark := " "
			if s.Active {
				mark = "*"
			}
			src := map[string]string{"env": "key from environment", "saved": "key saved", "local": "no key needed", "none": "no key"}[s.Source]
			extra := ""
			if s.NeedsURL {
				extra = "  (needs a base URL)"
			}
			fmt.Printf("%s %-11s %-34s %-24s %s%s\n", mark, s.ID, s.Label, src, s.Model, extra)
		}
		fmt.Println("\n* active. Environment variables win over saved keys. Override per run with: scan --agent --llm PROVIDER --model NAME")
		return nil
	case "set":
		if len(rest) != 1 {
			return fmt.Errorf("usage: torikomi llm set PROVIDER [--model M] [--base-url URL]")
		}
		p, ok := llm.Get(rest[0])
		if !ok {
			return fmt.Errorf("unknown provider %q (%s)", rest[0], llm.IDs())
		}
		key := ""
		if !p.NoKey {
			var err error
			if key, err = readKey(p); err != nil {
				return err
			}
			if key == "" {
				return fmt.Errorf("no key given, nothing saved")
			}
		}
		if p.NeedsURL && baseURL == "" {
			if cur, _ := llm.LoadConfig(); cur.URLs[p.ID] == "" && os.Getenv(p.URLEnv) == "" {
				return fmt.Errorf("%s needs --base-url (or %s)", p.Label, p.URLEnv)
			}
		}
		if err := llm.Save(p.ID, key, model, baseURL); err != nil {
			return err
		}
		fmt.Printf("Saved. %s is now the active provider. Check it with: torikomi llm test\n", p.Label)
		return nil
	case "use":
		if len(rest) != 1 {
			return fmt.Errorf("usage: torikomi llm use PROVIDER [--model M]")
		}
		if err := llm.Save(rest[0], "", model, baseURL); err != nil {
			return err
		}
		fmt.Println("Active provider:", rest[0])
		return nil
	case "remove":
		if len(rest) != 1 {
			return fmt.Errorf("usage: torikomi llm remove PROVIDER")
		}
		if err := llm.Remove(rest[0]); err != nil {
			return err
		}
		fmt.Println("Removed the saved key for", rest[0], "(an environment variable, if set, still applies).")
		return nil
	case "test":
		c, err := llm.Resolve(llm.Selection{Model: model})
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		out, err := c.Complete(ctx, "Reply with the single word: ok", "ping", 16)
		if err != nil {
			return fmt.Errorf("%s / %s failed: %w", c.P.ID, c.Model, err)
		}
		fmt.Printf("%s / %s answered: %s\n", c.P.ID, c.Model, strings.TrimSpace(out))
		return nil
	}
	return fmt.Errorf("unknown llm command %q", sub)
}

// readKey takes the key from a hidden prompt on a terminal, or from stdin when
// piped. It is never read from arguments.
func readKey(p llm.Provider) (string, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		var k string
		err := huh.NewInput().
			Title(p.Label + " API key").
			Description("Input is hidden. Get it from the provider's console; it is stored in ~/.torikomi/llm.json (0600).").
			EchoMode(huh.EchoModePassword).Value(&k).Run()
		return strings.TrimSpace(k), err
	}
	b, err := io.ReadAll(io.LimitReader(os.Stdin, 1024))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}
