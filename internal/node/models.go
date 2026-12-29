package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"agent-groups/internal/domain/shared"
)

// Runtime model discovery (contract v1).
//
// OpenCode models are probed on the node with a controlled, short-lived
// `opencode models --standalone` invocation (never the persistent driver, so
// there is no port/session conflict) and cached for 5 minutes. Claude Code
// publishes a small static alias catalog (not per-model probing). Other
// runtimes report unsupported/none. The probe result is part of the raw
// capabilities JSON; errors are sanitized single-line messages (no output,
// environment, credentials or local absolute paths).
const (
	modelsSourceProbe   = "probe"
	modelsSourceCatalog = "catalog"
	modelsSourceNone    = "none"

	modelsStatusOK          = "ok"
	modelsStatusError       = "error"
	modelsStatusUnsupported = "unsupported"

	modelsCacheTTL    = 5 * time.Minute
	modelsProbeLimit  = 10 * time.Second
	modelsOutputLimit = 512 * 1024
	modelsMaxModels   = 500
	modelsMaxErrorLen = 200
)

// Test seams.
var (
	modelsProbeTimeout = modelsProbeLimit
	modelsNow          = time.Now
)

// claudeModelCatalog is the static Claude Code alias catalog. Values are passed
// verbatim as the agent model / Claude `--model` alias.
var claudeModelCatalog = []string{"sonnet", "opus", "haiku"}

var modelIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9][A-Za-z0-9._:/@+-]*$`)

type cachedRuntimeModels struct {
	Models    []string
	Source    string
	Status    string
	Error     string
	FetchedAt time.Time
}

type runtimeModelCache struct {
	mu      sync.Mutex
	entries map[string]cachedRuntimeModels
	probing map[string]bool
}

var defaultModelCache = &runtimeModelCache{
	entries: map[string]cachedRuntimeModels{},
	probing: map[string]bool{},
}

// opencodeProbeMu serializes actual `opencode models` runs so background and
// explicit refreshes never race each other or spawn duplicate CLI processes.
var opencodeProbeMu sync.Mutex

// codexProbeMu serializes actual `codex debug models` runs so background and
// explicit refreshes never race each other or spawn duplicate CLI processes.
var codexProbeMu sync.Mutex

type opencodeProbeResult struct {
	Models []string
	Status string
	Error  string
}

// capBuffer keeps at most limit bytes written to it while still reporting a
// full write to the child process (so it never blocks on a full pipe).
type capBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (c *capBuffer) Write(p []byte) (int, error) {
	if c.buf.Len() < c.limit {
		remaining := c.limit - c.buf.Len()
		if len(p) > remaining {
			_, _ = c.buf.Write(p[:remaining])
		} else {
			_, _ = c.buf.Write(p)
		}
	}
	return len(p), nil
}

// parseOpenCodeModels extracts provider/model IDs from `opencode models`
// output. Blank lines and malformed lines are ignored; duplicates are removed
// while preserving output order.
func parseOpenCodeModels(raw string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, 32)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		if line == "" || len(line) > 200 {
			continue
		}
		if !modelIDPattern.MatchString(line) {
			continue
		}
		if seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, line)
		if len(out) >= modelsMaxModels {
			break
		}
	}
	return out
}

// parseCodexModels extracts model slugs from `codex debug models` JSON output
// (`{"models":[{"slug":"..."}, ...]}`). Malformed/empty entries are ignored;
// duplicates are removed while preserving order; the result is capped at
// modelsMaxModels. Invalid JSON yields an empty slice.
func parseCodexModels(raw string) []string {
	var payload struct {
		Models []json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return nil
	}
	seen := make(map[string]bool)
	out := make([]string, 0, len(payload.Models))
	for _, item := range payload.Models {
		var entry struct {
			Slug string `json:"slug"`
		}
		if err := json.Unmarshal(item, &entry); err != nil {
			continue
		}
		slug := strings.TrimSpace(entry.Slug)
		if slug == "" || seen[slug] {
			continue
		}
		seen[slug] = true
		out = append(out, slug)
		if len(out) >= modelsMaxModels {
			break
		}
	}
	return out
}

// sanitizeModelsError keeps modelsError single-line, bounded and free of
// control characters. Callers only pass fixed/controlled messages.
func sanitizeModelsError(msg string) string {
	msg = strings.Join(strings.Fields(msg), " ")
	msg = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, msg)
	if utf8.RuneCountInString(msg) > modelsMaxErrorLen {
		runes := []rune(msg)
		msg = string(runes[:modelsMaxErrorLen])
	}
	return strings.TrimSpace(msg)
}

func probeOpenCodeModels(ctx context.Context) opencodeProbeResult {
	fail := func(msg string) opencodeProbeResult {
		return opencodeProbeResult{
			Status: modelsStatusError,
			Error:  sanitizeModelsError(msg),
		}
	}
	path, err := exec.LookPath("opencode")
	if err != nil {
		return fail("opencode binary not found")
	}
	probeCtx, cancel := context.WithTimeout(ctx, modelsProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, path, "models", "--standalone")
	var stdout capBuffer
	stdout.limit = modelsOutputLimit
	cmd.Stdout = &stdout
	cmd.Stderr = &capBuffer{limit: 4096}
	if err := cmd.Run(); err != nil {
		if errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
			return fail(fmt.Sprintf("opencode models timed out after %s", modelsProbeTimeout))
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return fail(fmt.Sprintf("opencode models failed (exit %d)", exitErr.ExitCode()))
		}
		if errors.Is(err, context.Canceled) {
			return fail("opencode models canceled")
		}
		return fail("opencode models failed")
	}
	models := parseOpenCodeModels(stdout.buf.String())
	if len(models) == 0 {
		return fail("opencode models returned no models")
	}
	return opencodeProbeResult{Models: models, Status: modelsStatusOK}
}

// probeCodexModels runs `codex debug models` with the same bounded,
// sanitized-error semantics as probeOpenCodeModels. It returns the shared
// probe result shape so callers (C2) can cache it like OpenCode.
func probeCodexModels(ctx context.Context) opencodeProbeResult {
	const hint = "; check ~/.codex config"
	fail := func(msg string) opencodeProbeResult {
		return opencodeProbeResult{
			Status: modelsStatusError,
			Error:  sanitizeModelsError(msg),
		}
	}
	path, err := exec.LookPath("codex")
	if err != nil {
		return fail("codex binary not found")
	}
	probeCtx, cancel := context.WithTimeout(ctx, modelsProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, path, "debug", "models")
	var stdout capBuffer
	stdout.limit = modelsOutputLimit
	cmd.Stdout = &stdout
	cmd.Stderr = &capBuffer{limit: 4096}
	if err := cmd.Run(); err != nil {
		if errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
			return fail(fmt.Sprintf("codex debug models timed out after %s", modelsProbeTimeout))
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return fail(fmt.Sprintf("codex debug models failed (exit %d)", exitErr.ExitCode()) + hint)
		}
		if errors.Is(err, context.Canceled) {
			return fail("codex debug models canceled")
		}
		return fail("codex debug models failed" + hint)
	}
	models := parseCodexModels(stdout.buf.String())
	if len(models) == 0 {
		return fail("codex debug models returned no models" + hint)
	}
	return opencodeProbeResult{Models: models, Status: modelsStatusOK}
}

func (c *runtimeModelCache) snapshot(runtimeID string) (cachedRuntimeModels, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	res, ok := c.entries[runtimeID]
	if !ok {
		return cachedRuntimeModels{}, false
	}
	if res.Models != nil {
		res.Models = append([]string(nil), res.Models...)
	}
	return res, true
}

func (c *runtimeModelCache) isStale(runtimeID string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	res, ok := c.entries[runtimeID]
	return !ok || now.Sub(res.FetchedAt) >= modelsCacheTTL
}

func (c *runtimeModelCache) store(runtimeID string, res cachedRuntimeModels) {
	c.mu.Lock()
	c.entries[runtimeID] = res
	c.mu.Unlock()
}

// ensureRuntimeModelsAsync triggers one background model probe for runtimeID
// when it has no cached result yet or its cache TTL expired. It never blocks
// the caller (node.hello / heartbeat loops).
func ensureRuntimeModelsAsync(runtimeID string) {
	now := modelsNow()
	c := defaultModelCache
	if !c.isStale(runtimeID, now) {
		return
	}
	c.mu.Lock()
	if c.probing[runtimeID] {
		c.mu.Unlock()
		return
	}
	c.probing[runtimeID] = true
	c.mu.Unlock()
	go func() {
		defer func() {
			c.mu.Lock()
			delete(c.probing, runtimeID)
			c.mu.Unlock()
		}()
		_, _ = refreshRuntimeModels(context.Background(), runtimeID, false)
	}()
}

// ensureModelsAsync kicks off background model probes for every runtime that
// discovers models by probing its CLI (opencode and codex).
func ensureModelsAsync() {
	ensureRuntimeModelsAsync(shared.RuntimeOpencode)
	ensureRuntimeModelsAsync(shared.RuntimeCodex)
}

// refreshProbedRuntimeModels probes one CLI-backed runtime under mu. It honors
// the TTL cache, avoids a duplicate probe when a background probe already
// produced a fresh result, and keeps the last good model list on failure.
func refreshProbedRuntimeModels(ctx context.Context, runtimeID string, mu *sync.Mutex, force bool, probe func(context.Context) opencodeProbeResult) cachedRuntimeModels {
	requestedAt := modelsNow()
	mu.Lock()
	defer mu.Unlock()
	if prior, ok := defaultModelCache.snapshot(runtimeID); ok {
		if !force && modelsNow().Sub(prior.FetchedAt) < modelsCacheTTL {
			return prior
		}
		// A background probe that started after this explicit refresh
		// request already produced a fresh result; return it instead of
		// probing twice and risking the Hub's 20s ack budget.
		if force && !prior.FetchedAt.Before(requestedAt) {
			return prior
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	p := probe(ctx)
	res := cachedRuntimeModels{
		Models:    p.Models,
		Source:    modelsSourceProbe,
		Status:    p.Status,
		Error:     p.Error,
		FetchedAt: modelsNow().UTC(),
	}
	if res.Status != modelsStatusOK {
		// Keep the last good list on failure (may be stale); the status and
		// error tell the UI why it is stale.
		if prior, ok := defaultModelCache.snapshot(runtimeID); ok && len(prior.Models) > 0 {
			res.Models = prior.Models
		}
		res.Error = sanitizeModelsError(res.Error)
	}
	defaultModelCache.store(runtimeID, res)
	return res
}

// refreshRuntimeModels runs model discovery for runtimeID and returns the
// stored result. When force is false and a fresh cached result exists it is
// returned without probing. Unsupported runtimes are a no-op.
func refreshRuntimeModels(ctx context.Context, runtimeID string, force bool) (cachedRuntimeModels, error) {
	switch runtimeID {
	case shared.RuntimeOpencode:
		return refreshProbedRuntimeModels(ctx, shared.RuntimeOpencode, &opencodeProbeMu, force, probeOpenCodeModels), nil
	case shared.RuntimeCodex:
		return refreshProbedRuntimeModels(ctx, shared.RuntimeCodex, &codexProbeMu, force, probeCodexModels), nil
	case shared.RuntimeClaude:
		return cachedRuntimeModels{
			Models:    append([]string(nil), claudeModelCatalog...),
			Source:    modelsSourceCatalog,
			Status:    modelsStatusOK,
			FetchedAt: modelsNow().UTC(),
		}, nil
	default:
		return cachedRuntimeModels{}, nil
	}
}

// handleModelsRefresh executes one hub.node.models.refresh request. An empty
// runtime refreshes every runtime that supports model discovery. A probe
// failure is recorded in capabilities (modelsStatus/modelsError), not returned
// as an ack error: HTTP 200 means the refresh flow ran, per-runtime outcome is
// read from capabilities.runtimes[].
func handleModelsRefresh(ctx context.Context, runtimeID string) error {
	runtimeID = strings.TrimSpace(runtimeID)
	if runtimeID != "" && !shared.IsRuntime(runtimeID) {
		return shared.BadArg("unknown runtime: " + runtimeID)
	}
	if runtimeID == "" {
		if _, err := refreshRuntimeModels(ctx, shared.RuntimeOpencode, true); err != nil {
			return err
		}
		if _, err := refreshRuntimeModels(ctx, shared.RuntimeCodex, true); err != nil {
			return err
		}
		_, _ = refreshRuntimeModels(ctx, shared.RuntimeClaude, true)
		return nil
	}
	_, err := refreshRuntimeModels(ctx, runtimeID, true)
	return err
}

// resetModelCacheForTest waits for in-flight background probes then clears the
// cached model state. Tests use it to isolate probe fixtures.
func resetModelCacheForTest() {
	deadline := time.Now().Add(15 * time.Second)
	for {
		defaultModelCache.mu.Lock()
		busy := len(defaultModelCache.probing) > 0
		defaultModelCache.mu.Unlock()
		if !busy || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	opencodeProbeMu.Lock()
	defer opencodeProbeMu.Unlock()
	codexProbeMu.Lock()
	defer codexProbeMu.Unlock()
	defaultModelCache.mu.Lock()
	defaultModelCache.entries = map[string]cachedRuntimeModels{}
	defaultModelCache.probing = map[string]bool{}
	defaultModelCache.mu.Unlock()
}
