package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// repoSkill is one embedded skill markdown file. Title comes from the H1 line
// (like agents.SkillContent); Body is what counts as the skill body in the Hub.
type repoSkill struct {
	ID    string
	Title string
	Body  string
}

func splitSkillMarkdown(id, raw string) (title, body string) {
	text := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && strings.HasPrefix(lines[0], "# ") {
		title = strings.TrimSpace(strings.TrimPrefix(lines[0], "# "))
		text = strings.TrimSpace(strings.Join(lines[1:], "\n"))
	}
	if title == "" {
		title = id
	}
	return title, text
}

func loadRepoSkills(root string) ([]repoSkill, error) {
	dir := filepath.Join(root, repoSkillDir)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]repoSkill, 0, len(ents))
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		id := strings.TrimSuffix(e.Name(), ".md")
		title, body := splitSkillMarkdown(id, string(raw))
		out = append(out, repoSkill{ID: id, Title: title, Body: body})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

type skillComparison struct {
	ID        string
	OK        bool
	RepoBody  string
	LiveBody  string
	RepoBytes int
	LiveBytes int
	RepoSHA   string
	LiveSHA   string
	Note      string

	// LiveMissing marks a repo skill with no live skill row at all (PATCH cannot
	// create it; sync-skills must refuse --apply). LiveKind is the live
	// createdByKind so the sync path can refuse to touch non-platform skills.
	LiveMissing bool
	LiveKind    string
}

// compareSkillBodies compares normalized bodies (H1 stripped from repo markdown,
// CRLF normalized, outer whitespace trimmed). Only createdByKind=platform live
// skills missing from the repo are flagged; custom skills are ignored.
func compareSkillBodies(repo []repoSkill, live []liveSkill) []skillComparison {
	liveByID := map[string]liveSkill{}
	for _, s := range live {
		liveByID[s.ID] = s
	}
	seen := map[string]bool{}
	out := make([]skillComparison, 0, len(repo))
	for _, rs := range repo {
		seen[rs.ID] = true
		c := skillComparison{
			ID:        rs.ID,
			RepoBody:  rs.Body,
			RepoBytes: len(rs.Body),
			RepoSHA:   sha256Hex([]byte(rs.Body)),
		}
		lv, ok := liveByID[rs.ID]
		if !ok {
			c.Note = "live skill missing"
			c.LiveMissing = true
			out = append(out, c)
			continue
		}
		c.LiveKind = lv.CreatedByKind
		c.LiveBody = normalizePlain(lv.Body)
		c.LiveBytes = len(c.LiveBody)
		c.LiveSHA = sha256Hex([]byte(c.LiveBody))
		c.OK = c.RepoBody == c.LiveBody
		if !c.OK {
			c.Note = "body differs"
		} else if !lv.Enabled {
			c.Note = "note: live skill is disabled"
		}
		out = append(out, c)
	}
	for _, lv := range live {
		if seen[lv.ID] || lv.CreatedByKind != "platform" {
			continue
		}
		body := normalizePlain(lv.Body)
		out = append(out, skillComparison{
			ID:        lv.ID,
			LiveBody:  body,
			LiveBytes: len(body),
			LiveSHA:   sha256Hex([]byte(body)),
			Note:      "live platform skill not present in repo",
			LiveKind:  lv.CreatedByKind,
		})
	}
	return out
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// firstDiffLine gives a compact pointer to where two normalized texts diverge.
func firstDiffLine(a, b string) string {
	la := strings.Split(a, "\n")
	lb := strings.Split(b, "\n")
	n := len(la)
	if len(lb) < n {
		n = len(lb)
	}
	for i := 0; i < n; i++ {
		if la[i] != lb[i] {
			return fmt.Sprintf("line %d: repo=%q live=%q", i+1, clip(la[i], 100), clip(lb[i], 100))
		}
	}
	if len(la) != len(lb) {
		return fmt.Sprintf("line count: repo=%d live=%d", len(la), len(lb))
	}
	return ""
}

type playbookResult struct {
	OK            bool
	RepoBytes     int
	LiveBytes     int
	RepoSHA       string
	LiveSHA       string
	BodyEqual     bool
	HasProvenance bool
	SourceCommit  string
	SourceSHA     string
	Version       string
	SyncedAt      string
	Problems      []string
}

// evaluatePlaybook compares the repo Playbook with the live project-knowledge
// copy: the live body (after its provenance comment) must equal the repo text,
// and the provenance must carry the current source sha256/commit/version.
func evaluatePlaybook(repoContent []byte, liveContent string) playbookResult {
	repoNorm := normalizePlain(string(repoContent))
	liveNormRaw := normalizePlain(liveContent)
	res := playbookResult{
		RepoBytes: len(repoNorm),
		LiveBytes: len(liveNormRaw),
		RepoSHA:   sha256Hex(repoContent),
		LiveSHA:   sha256Hex([]byte(liveNormRaw)),
	}
	prov, body, has := splitPlaybookProvenance(liveContent)
	res.HasProvenance = has
	bodyNorm := normalizePlain(body)
	res.BodyEqual = repoNorm == bodyNorm
	if !res.BodyEqual {
		detail := "body differs"
		if d := firstDiffLine(repoNorm, bodyNorm); d != "" {
			detail += " (" + d + ")"
		}
		res.Problems = append(res.Problems, detail)
	}
	if !has {
		res.Problems = append(res.Problems, "live playbook has no agent-groups:playbook-source provenance block")
		return res
	}
	for _, k := range []string{"source_path", "source_commit", "source_sha256", "playbook_version", "synced_at"} {
		if strings.TrimSpace(prov[k]) == "" {
			res.Problems = append(res.Problems, "provenance missing "+k)
		}
	}
	res.SourceCommit = prov["source_commit"]
	res.SourceSHA = prov["source_sha256"]
	res.Version = prov["playbook_version"]
	res.SyncedAt = prov["synced_at"]
	if got, want := prov["source_path"], repoPlaybookPath; got != "" && got != want {
		res.Problems = append(res.Problems, fmt.Sprintf("source_path=%q want %q", got, want))
	}
	if !sourceCommitRe.MatchString(prov["source_commit"]) {
		res.Problems = append(res.Problems, fmt.Sprintf("source_commit=%q is not a 7-40 hex git commit", prov["source_commit"]))
	}
	if !sourceSHA256Re.MatchString(prov["source_sha256"]) {
		res.Problems = append(res.Problems, fmt.Sprintf("source_sha256=%q is not a sha256 hex digest", prov["source_sha256"]))
	} else if prov["source_sha256"] != res.RepoSHA {
		res.Problems = append(res.Problems, fmt.Sprintf("source_sha256=%s does not match current repo sha256=%s (stale sync)", prov["source_sha256"], res.RepoSHA))
	}
	if want := playbookVersion(repoContent); want != "" {
		if got := prov["playbook_version"]; got != want {
			res.Problems = append(res.Problems, fmt.Sprintf("playbook_version=%q want %q (from repo H1)", got, want))
		}
	} else {
		res.Problems = append(res.Problems, "cannot parse a (vX.Y) version from repo Playbook H1")
	}
	if ts := prov["synced_at"]; ts != "" {
		if _, err := time.Parse(time.RFC3339, ts); err != nil {
			res.Problems = append(res.Problems, fmt.Sprintf("synced_at=%q is not RFC3339", ts))
		}
	}
	res.OK = len(res.Problems) == 0
	return res
}

// ----- docs version anchors -----

type anchorSpec struct {
	Name    string
	File    string
	Pattern string
}

type anchorResult struct {
	Name string
	File string
	Got  string
	Want string
	OK   bool
	Err  string
}

// Prompt-version anchors: each doc's "current prompt version" statement must
// agree with PromptVersion in internal/domain/agents/prompt_layers.go. Older
// versions may still be mentioned as history; only these anchored statements
// are checked.
var promptAnchorSpecs = []anchorSpec{
	{"docs/collaboration.md current PromptVersion", "docs/collaboration.md", "当前实现以 \\*\\*PromptVersion `([^`]+)`\\*\\* 为准"},
	{"docs/glossary.md current PromptVersion", "docs/glossary.md", "当前 PromptVersion = (prompt-v[0-9]+)"},
	{"docs/guide/operator.md current prompt", "docs/guide/operator.md", "角色层与 Skills（当前 (prompt-v[0-9]+)）"},
	{"docs/guide/boss-usage.md current prompt", "docs/guide/boss-usage.md", "角色层与 Skills（当前 (prompt-v[0-9]+)）"},
	{"README.md glossary prompt", "README.md", "固定 L0 `Terms we use`，(prompt-v[0-9]+)"},
	{"README.md collaboration prompt", "README.md", "角色层/(prompt-v[0-9]+)、"},
	{"docs/README.md collaboration prompt", "docs/README.md", "固定 L0、(prompt-v[0-9]+)、"},
	{"docs/guide/troubleshooting.md promptVersion", "docs/guide/troubleshooting.md", "`promptVersion` 应为 `(prompt-v[0-9]+)`"},
}

// Release-version anchors: the "current production" statements in README /
// guide docs must equal the live Hub /api/v1/health version.
var releaseAnchorSpecs = []anchorSpec{
	{"README.md status production version", "README.md", "生产已部署 \\*\\*`([^`]+)`（"},
	{"README.md current production", "README.md", "\\*\\*当前生产（[^）]+）\\*\\*：`([^`]+)`"},
	{"docs/guide/deploy.md current production", "docs/guide/deploy.md", "状态：当前生产 \\*\\*`([^`]+)`（"},
	{"docs/guide/operator.md current production", "docs/guide/operator.md", "当前生产 `([^`]+)`"},
	{"docs/guide/boss-usage.md current production", "docs/guide/boss-usage.md", "当前生产 `([^`]+)`"},
}

func evaluateAnchorSpecs(repoRoot string, specs []anchorSpec, want string) []anchorResult {
	out := make([]anchorResult, 0, len(specs))
	for _, sp := range specs {
		r := anchorResult{Name: sp.Name, File: sp.File, Want: want}
		raw, err := os.ReadFile(filepath.Join(repoRoot, sp.File))
		if err != nil {
			r.Err = "read: " + err.Error()
			out = append(out, r)
			continue
		}
		re, err := regexp.Compile(sp.Pattern)
		if err != nil {
			r.Err = "bad anchor regex: " + err.Error()
			out = append(out, r)
			continue
		}
		matches := re.FindAllStringSubmatch(string(raw), -1)
		if len(matches) == 0 {
			r.Err = "anchor not found"
			out = append(out, r)
			continue
		}
		r.OK = true
		for _, m := range matches {
			if len(m) < 2 {
				r.OK = false
				r.Err = "pattern has no capture group"
				break
			}
			got := strings.TrimSpace(m[1])
			r.Got = got
			if got != want {
				r.OK = false
			}
		}
		out = append(out, r)
	}
	return out
}

func resolveProjectID(ctx context.Context, c *hubClient, explicit string) (string, error) {
	if v := strings.TrimSpace(explicit); v != "" {
		return v, nil
	}
	projects, err := c.listProjects(ctx)
	if err != nil {
		return "", err
	}
	active := make([]projectRef, 0, len(projects))
	for _, p := range projects {
		if p.Status != "archived" {
			active = append(active, p)
		}
	}
	if len(active) == 1 {
		return active[0].ID, nil
	}
	for _, p := range active {
		if p.Name == "Agent Groups" {
			return p.ID, nil
		}
	}
	return "", fmt.Errorf("cannot auto-select project (%d active); pass --project-id or set %s", len(active), defaultProjectEnv)
}

func printAnchorResults(results []anchorResult) int {
	drift := 0
	for _, r := range results {
		status := "OK"
		if !r.OK {
			status = "DRIFT"
			drift++
		}
		detail := ""
		if r.Err != "" {
			detail = " (" + r.Err + ")"
		}
		fmt.Printf("ANCHOR %-5s %-46s got=%s want=%s%s\n", status, r.Name, r.Got, r.Want, detail)
	}
	return drift
}

// runCheck is the read-only drift check. Exit codes: 0 OK, 1 drift, 2 error.
func runCheck(args []string) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cf := addCommonFlags(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "livecheck check: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	repoRoot, err := cf.repo()
	if err != nil {
		fmt.Fprintln(os.Stderr, "livecheck check:", err)
		return 2
	}
	client, err := cf.client()
	if err != nil {
		fmt.Fprintln(os.Stderr, "livecheck check:", err)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	wantPrompt, err := sourcePromptVersion(repoRoot)
	if err != nil {
		fmt.Fprintln(os.Stderr, "livecheck check: prompt version source:", err)
		return 2
	}
	health, err := client.health(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "livecheck check: health:", err)
		return 2
	}

	fmt.Printf("livecheck check: hub=%s repo=%s\n", client.baseURL, repoRoot)
	fmt.Printf("LIVE version=%s status=%s prompt=%s\n", health.Version, health.Status, wantPrompt)

	drift := 0

	// 1) Repo skill markdown bodies ↔ live Hub skills.
	repoSkills, err := loadRepoSkills(repoRoot)
	if err != nil {
		fmt.Fprintln(os.Stderr, "livecheck check: load repo skills:", err)
		return 2
	}
	liveSkills, err := client.listSkills(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "livecheck check: list live skills:", err)
		return 2
	}
	results := compareSkillBodies(repoSkills, liveSkills)
	for _, r := range results {
		status := "OK"
		if !r.OK {
			status = "DRIFT"
			drift++
		}
		fmt.Printf("SKILL %-18s %-5s repo=%dB sha256=%s live=%dB sha256=%s", r.ID, status, r.RepoBytes, r.RepoSHA, r.LiveBytes, r.LiveSHA)
		if r.Note != "" {
			fmt.Printf(" (%s)", r.Note)
		}
		fmt.Println()
		if !r.OK && r.RepoBody != "" && r.LiveBody != "" {
			if d := firstDiffLine(r.RepoBody, r.LiveBody); d != "" {
				fmt.Printf("      first-diff: %s\n", d)
			}
		}
	}

	// 2) Repo Playbook ↔ live project-knowledge Playbook (after provenance strip).
	projectID, err := resolveProjectID(ctx, client, cf.projectID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "livecheck check:", err)
		return 2
	}
	repoPB, err := os.ReadFile(filepath.Join(repoRoot, repoPlaybookPath))
	if err != nil {
		fmt.Fprintln(os.Stderr, "livecheck check: read repo playbook:", err)
		return 2
	}
	livePB, err := client.getKnowledgeFile(ctx, projectID, knowledgePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "livecheck check: read live playbook (project %s path %s): %v\n", projectID, knowledgePath, err)
		return 2
	}
	pb := evaluatePlaybook(repoPB, livePB.Content)
	pbStatus := "OK"
	if !pb.OK {
		pbStatus = "DRIFT"
		drift++
	}
	fmt.Printf("PLAYBOOK %-5s project=%s repo=%dB sha256=%s live=%dB sha256=%s provenance=%v source_commit=%s source_sha256=%s version=%s synced_at=%s\n",
		pbStatus, projectID, pb.RepoBytes, pb.RepoSHA, pb.LiveBytes, pb.LiveSHA, pb.HasProvenance, pb.SourceCommit, pb.SourceSHA, pb.Version, pb.SyncedAt)
	for _, p := range pb.Problems {
		fmt.Printf("      problem: %s\n", p)
	}

	// 3) Docs version anchors (prompt version + live release version).
	anchorRes := append(evaluateAnchorSpecs(repoRoot, promptAnchorSpecs, wantPrompt),
		evaluateAnchorSpecs(repoRoot, releaseAnchorSpecs, health.Version)...)
	drift += printAnchorResults(anchorRes)

	if drift > 0 {
		fmt.Printf("RESULT: DRIFT — %d finding(s); exit 1\n", drift)
		return 1
	}
	fmt.Println("RESULT: OK — skill bodies, playbook + provenance, and docs anchors match")
	return 0
}
