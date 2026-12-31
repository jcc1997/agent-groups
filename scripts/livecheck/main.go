// Command livecheck checks that the canonical repo guidance matches the live
// Agent Groups Hub, and (explicitly, with --apply) syncs platform skills from
// the repo. Plain `check` is read-only.
//
// Usage:
//
//	go run ./scripts/livecheck check --hub-url "$AG_HUB_URL"
//	go run ./scripts/livecheck sync-skills --hub-url "$AG_HUB_URL"            # dry-run
//	go run ./scripts/livecheck sync-skills --hub-url "$AG_HUB_URL" --apply    # PATCH drifted skills
//	go run ./scripts/livecheck playbook-payload --source-commit "$(git rev-parse HEAD)"
//
// The boss token is read from the env var named by --token-env (default
// AG_BOSS_TOKEN). It is never accepted on the command line and never printed.
package main

import (
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	defaultHubEnv     = "AG_HUB_URL"
	defaultTokenEnv   = "AG_BOSS_TOKEN"
	defaultProjectEnv = "AG_PROJECT_ID"

	repoSkillDir     = "internal/domain/agents/skills"
	repoPlaybookPath = "docs/project/playbook.md"
	promptLayersFile = "internal/domain/agents/prompt_layers.go"
	knowledgePath    = "playbook.md"
)

const usageText = `livecheck — repo ↔ live Agent Groups guidance drift check

Commands:
  check                   Read-only: compare repo skill bodies ↔ live Hub skills,
                          verify repo docs/project/playbook.md is a pointer page
                          and the live Hub project Playbook is present (the Hub
                          Playbook is the single authoritative source), and check
                          docs version anchors.
                          Exits 0 when everything matches, 1 on drift, 2 on error.
  sync-skills             Plan (dry-run) or --apply PATCH platform skill bodies
                          from the repo. Prints each change; verifies afterwards.
  playbook-payload        Retired: the Hub project Playbook is the single
                          authoritative source (repo playbook is a pointer page).

Common flags:
  --hub-url URL           Hub base URL (default $AG_HUB_URL).
  --token-env NAME        Env var holding the boss token (default AG_BOSS_TOKEN).
  --repo-root DIR         Repository root (default .).
  --project-id ID         Project holding knowledge/playbook.md (default
                          $AG_PROJECT_ID, else auto-detect the single active project).

Examples:
  export AG_HUB_URL="https://43-153-79-19.sslip.io"
  # AG_BOSS_TOKEN is provided by the environment — never paste tokens into files or logs.
  go run ./scripts/livecheck check
  go run ./scripts/livecheck sync-skills                 # dry-run
  go run ./scripts/livecheck sync-skills --apply         # lead-run production PATCH
  go run ./scripts/livecheck playbook-payload --source-commit "$(git rev-parse HEAD)" --output /tmp/ag-playbook-sync.md
`

// commonFlags are shared by the check and sync-skills subcommands.
type commonFlags struct {
	hubURL    string
	tokenEnv  string
	repoRoot  string
	projectID string
}

func addCommonFlags(fs *flag.FlagSet) *commonFlags {
	c := &commonFlags{}
	fs.StringVar(&c.hubURL, "hub-url", os.Getenv(defaultHubEnv), "Hub base URL (default $AG_HUB_URL)")
	fs.StringVar(&c.tokenEnv, "token-env", defaultTokenEnv, "env var holding the boss token (never pass a token on the command line)")
	fs.StringVar(&c.repoRoot, "repo-root", ".", "repository root")
	fs.StringVar(&c.projectID, "project-id", os.Getenv(defaultProjectEnv), "project id holding knowledge/playbook.md")
	return c
}

func (c *commonFlags) client() (*hubClient, error) {
	hub := strings.TrimSpace(c.hubURL)
	if hub == "" {
		return nil, fmt.Errorf("missing Hub URL: pass --hub-url or set %s", defaultHubEnv)
	}
	token := strings.TrimSpace(os.Getenv(c.tokenEnv))
	if token == "" {
		return nil, fmt.Errorf("missing boss token: set env %s (tokens are read from the environment only and never printed)", c.tokenEnv)
	}
	return newHubClient(hub, token), nil
}

func (c *commonFlags) repo() (string, error) {
	return resolveRepoRoot(c.repoRoot)
}

func resolveRepoRoot(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(abs, repoSkillDir)); err != nil {
		return "", fmt.Errorf("repo root %q has no %s: %w", abs, repoSkillDir, err)
	}
	if _, err := os.Stat(filepath.Join(abs, repoPlaybookPath)); err != nil {
		return "", fmt.Errorf("repo root %q has no %s: %w", abs, repoPlaybookPath, err)
	}
	return abs, nil
}

func urlPath(s string) string  { return url.PathEscape(s) }
func urlQuery(s string) string { return url.QueryEscape(s) }

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usageText)
		os.Exit(2)
	}
	cmd := os.Args[1]
	args := os.Args[2:]
	var code int
	switch cmd {
	case "check":
		code = runCheck(args)
	case "sync-skills":
		code = runSyncSkills(args)
	case "playbook-payload":
		code = runPlaybookPayload(args)
	case "help", "-h", "--help":
		fmt.Print(usageText)
		code = 0
	default:
		fmt.Fprintf(os.Stderr, "livecheck: unknown command %q\n\n%s", cmd, usageText)
		code = 2
	}
	os.Exit(code)
}

var promptVersionSourceRe = regexp.MustCompile(`const\s+PromptVersion\s*=\s*"([^"]+)"`)

// sourcePromptVersion reads the single source of truth from prompt_layers.go.
func sourcePromptVersion(repoRoot string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, promptLayersFile))
	if err != nil {
		return "", err
	}
	m := promptVersionSourceRe.FindSubmatch(raw)
	if m == nil {
		return "", fmt.Errorf("no `const PromptVersion = \"...\"` in %s", promptLayersFile)
	}
	return string(m[1]), nil
}
