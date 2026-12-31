package architecture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Static guards for the release/CI gates (ENG-02):
//   - .github/workflows/ci.yml runs PR checks and a full verify on main.
//   - .github/workflows/release.yml gates deploy on ancestry (origin/main AND
//     origin/main), a same-commit `make verify`, a built artifact, and the
//     protected "production" environment.
// Expressions inside run: scripts are already banned for every workflow by
// TestWorkflowsDoNotInterpolateExpressionsIntoRun; these tests check structure
// on the parsed YAML rather than exact script text where possible.

func loadWorkflowYAML(t *testing.T, rel string) (*yaml.Node, string) {
	t.Helper()
	root := repoRoot(t)
	path := filepath.Join(root, rel)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		t.Fatalf("%s: empty YAML document", rel)
	}
	return &doc, string(data)
}

func docRoot(doc *yaml.Node) *yaml.Node {
	if doc.Kind == yaml.DocumentNode && len(doc.Content) > 0 {
		return doc.Content[0]
	}
	return doc
}

func mapGet(n *yaml.Node, key string) *yaml.Node {
	if n == nil {
		return nil
	}
	n = docRoot(n)
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Kind == yaml.ScalarNode && n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func scalarString(n *yaml.Node) string {
	if n == nil || n.Kind != yaml.ScalarNode {
		return ""
	}
	return n.Value
}

func stringList(n *yaml.Node) []string {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case yaml.ScalarNode:
		return []string{n.Value}
	case yaml.SequenceNode:
		var out []string
		for _, c := range n.Content {
			if c.Kind == yaml.ScalarNode {
				out = append(out, c.Value)
			}
		}
		return out
	case yaml.MappingNode:
		// GitHub allows `needs: {job: ...}`? Not in practice, but keep keys as names.
		var out []string
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Kind == yaml.ScalarNode {
				out = append(out, n.Content[i].Value)
			}
		}
		return out
	}
	return nil
}

func workflowJobs(t *testing.T, doc *yaml.Node) map[string]*yaml.Node {
	t.Helper()
	jobs := mapGet(doc, "jobs")
	if jobs == nil || jobs.Kind != yaml.MappingNode {
		t.Fatalf("workflow has no jobs mapping")
	}
	out := map[string]*yaml.Node{}
	for i := 0; i+1 < len(jobs.Content); i += 2 {
		out[jobs.Content[i].Value] = jobs.Content[i+1]
	}
	return out
}

func jobSteps(job *yaml.Node) []*yaml.Node {
	steps := mapGet(job, "steps")
	if steps == nil || steps.Kind != yaml.SequenceNode {
		return nil
	}
	return steps.Content
}

type workflowStep struct {
	uses            string
	name            string
	run             string
	ifCond          string
	continueOnError string
	env             *yaml.Node
	with            *yaml.Node
}

func decodeSteps(job *yaml.Node) []workflowStep {
	var out []workflowStep
	for _, s := range jobSteps(job) {
		out = append(out, workflowStep{
			uses:            scalarString(mapGet(s, "uses")),
			name:            scalarString(mapGet(s, "name")),
			run:             scalarString(mapGet(s, "run")),
			ifCond:          scalarString(mapGet(s, "if")),
			continueOnError: scalarString(mapGet(s, "continue-on-error")),
			env:             mapGet(s, "env"),
			with:            mapGet(s, "with"),
		})
	}
	return out
}

func jobRunScripts(job *yaml.Node) string {
	var b strings.Builder
	for _, s := range decodeSteps(job) {
		b.WriteString(s.run)
		b.WriteString("\n")
	}
	return b.String()
}

func jobContainsSubstring(job *yaml.Node, sub string) bool {
	if job == nil {
		return false
	}
	if job.Kind == yaml.ScalarNode {
		return strings.Contains(job.Value, sub)
	}
	for _, c := range job.Content {
		if jobContainsSubstring(c, sub) {
			return true
		}
	}
	return false
}

func stepsUse(steps []workflowStep, want string) bool {
	for _, s := range steps {
		if s.uses == want {
			return true
		}
	}
	return false
}

// usesAction reports whether a step references the given owner/repo action at
// any ref. Workflows pin actions to full commit SHAs (ENG-07); the pin itself
// is enforced for every workflow by TestWorkflowActionsPinnedToCommitSHA.
func usesAction(s workflowStep, repo string) bool {
	ref := s.uses
	if i := strings.Index(ref, "@"); i >= 0 {
		ref = ref[:i]
	}
	return ref == repo
}

func stepsUseAction(steps []workflowStep, repo string) bool {
	for _, s := range steps {
		if usesAction(s, repo) {
			return true
		}
	}
	return false
}

func findStepUsingAction(steps []workflowStep, repo string) (workflowStep, bool) {
	for _, s := range steps {
		if usesAction(s, repo) {
			return s, true
		}
	}
	return workflowStep{}, false
}

func findStep(steps []workflowStep, pred func(workflowStep) bool) (workflowStep, bool) {
	for _, s := range steps {
		if pred(s) {
			return s, true
		}
	}
	return workflowStep{}, false
}

func assertReadOnlyPermissions(t *testing.T, rel string, doc *yaml.Node) {
	t.Helper()
	perms := mapGet(doc, "permissions")
	if perms == nil {
		t.Fatalf("%s: top-level permissions must be set (contents: read)", rel)
	}
	if perms.Kind == yaml.ScalarNode {
		if perms.Value != "read-all" {
			t.Fatalf("%s: permissions = %q, want read-only", rel, perms.Value)
		}
		return
	}
	if perms.Kind != yaml.MappingNode {
		t.Fatalf("%s: unexpected permissions node kind %d", rel, perms.Kind)
	}
	sawContentsRead := false
	for i := 0; i+1 < len(perms.Content); i += 2 {
		k, v := perms.Content[i].Value, perms.Content[i+1]
		val := scalarString(v)
		if val != "read" && val != "none" {
			t.Errorf("%s: permissions.%s = %q, want read/none", rel, k, val)
		}
		if k == "contents" && val == "read" {
			sawContentsRead = true
		}
	}
	if !sawContentsRead {
		t.Errorf("%s: permissions must grant contents: read for checkout", rel)
	}
}

func assertJobsHaveTimeout(t *testing.T, rel string, jobs map[string]*yaml.Node) {
	t.Helper()
	for name, job := range jobs {
		tm := mapGet(job, "timeout-minutes")
		if tm == nil || tm.Kind != yaml.ScalarNode || scalarString(tm) == "" {
			t.Errorf("%s: job %q must set timeout-minutes", rel, name)
		}
	}
}

func assertSetupHarness(t *testing.T, rel, jobName string, steps []workflowStep) {
	t.Helper()
	pnpmStep, ok := findStepUsingAction(steps, "pnpm/action-setup")
	if !ok {
		t.Errorf("%s job %s: missing pnpm/action-setup", rel, jobName)
	} else {
		if v := scalarString(mapGet(pnpmStep.with, "version")); v != "" {
			t.Errorf("%s job %s: pnpm/action-setup must not hardcode version %q; read web/package.json packageManager via package_json_file (ENG-07)", rel, jobName, v)
		}
		if f := scalarString(mapGet(pnpmStep.with, "package_json_file")); f != "web/package.json" {
			t.Errorf("%s job %s: pnpm/action-setup package_json_file = %q, want web/package.json (ENG-07)", rel, jobName, f)
		}
	}
	if !stepsUseAction(steps, "actions/setup-go") {
		t.Errorf("%s job %s: missing actions/setup-go", rel, jobName)
	}
	nodeStep, ok := findStepUsingAction(steps, "actions/setup-node")
	if !ok {
		t.Errorf("%s job %s: missing actions/setup-node", rel, jobName)
	} else {
		if v := scalarString(mapGet(nodeStep.with, "node-version")); v != "" {
			t.Errorf("%s job %s: setup-node must not hardcode node-version %q; use node-version-file .nvmrc (ENG-07)", rel, jobName, v)
		}
		if f := scalarString(mapGet(nodeStep.with, "node-version-file")); f != ".nvmrc" {
			t.Errorf("%s job %s: setup-node node-version-file = %q, want .nvmrc (ENG-07)", rel, jobName, f)
		}
	}
}

func assertE2EEnvironment(t *testing.T, rel, jobName string, steps []workflowStep) {
	t.Helper()
	found := map[string]bool{
		"e2e npm ci":          false,
		"playwright chromium": false,
		"sqlite3":             false,
	}
	for _, s := range steps {
		if strings.Contains(s.run, "npm ci") {
			found["e2e npm ci"] = true
		}
		if strings.Contains(s.run, "playwright install") && strings.Contains(s.run, "chromium") {
			found["playwright chromium"] = true
		}
		if strings.Contains(s.run, "sqlite3") {
			found["sqlite3"] = true
		}
	}
	for what, ok := range found {
		if !ok {
			t.Errorf("%s job %s: missing setup step for %s (make verify needs full E2E env)", rel, jobName, what)
		}
	}
}

func TestCIWorkflowRunsPRAndMainChecks(t *testing.T) {
	const rel = ".github/workflows/ci.yml"
	doc, raw := loadWorkflowYAML(t, rel)
	assertReadOnlyPermissions(t, rel, doc)
	if strings.Contains(raw, "secrets.") {
		t.Errorf("%s must not reference repository secrets", rel)
	}

	on := mapGet(doc, "on")
	if on == nil {
		t.Fatalf("%s: missing on: trigger", rel)
	}
	if mapGet(on, "pull_request") == nil {
		t.Errorf("%s: must trigger on pull_request", rel)
	}
	// #104: push-to-main must no longer auto-run the full main-verify. PRs are
	// gated by pr-gate (with the branch required to be up to date with main)
	// and releases run the full verify on the tag; workflow_dispatch keeps an
	// opt-in manual full verify.
	if mapGet(on, "push") != nil {
		t.Errorf("%s: on.push must be removed (push-to-main must not auto-run main-verify; #104)", rel)
	}
	if mapGet(on, "workflow_dispatch") == nil {
		t.Errorf("%s: missing workflow_dispatch trigger (manual main-verify stays available)", rel)
	}

	// Concurrency: PR runs may cancel older runs of the same PR, but a manual
	// main-verify (workflow_dispatch) must not be cancelled. Scope the group
	// by event + ref so pull_request and workflow_dispatch never share a group.
	concurrency := mapGet(doc, "concurrency")
	if concurrency == nil {
		t.Fatalf("%s: missing concurrency:", rel)
	}
	if group := scalarString(mapGet(concurrency, "group")); !strings.Contains(group, "github.ref") || !strings.Contains(group, "github.event_name") {
		t.Errorf("%s: concurrency.group = %q, want an event+ref scoped group", rel, group)
	}
	cancel := scalarString(mapGet(concurrency, "cancel-in-progress"))
	if !strings.Contains(cancel, "github.event_name") || !strings.Contains(cancel, "pull_request") {
		t.Errorf("%s: concurrency.cancel-in-progress = %q, want cancel only for pull_request events (a manual main-verify dispatch must not be cancelled)", rel, cancel)
	}

	jobs := workflowJobs(t, doc)
	assertJobsHaveTimeout(t, rel, jobs)

	var prJob, mainJob *yaml.Node
	for name, job := range jobs {
		if cond := scalarString(mapGet(job, "if")); strings.Contains(cond, "pull_request") {
			prJob = job
		}
		if cond := scalarString(mapGet(job, "if")); strings.Contains(cond, "workflow_dispatch") {
			mainJob = job
		}
		_ = name
	}
	if prJob == nil {
		t.Fatalf("%s: no PR job (if: github.event_name == 'pull_request')", rel)
	}
	if mainJob == nil {
		t.Fatalf("%s: no manual main-verify job (if: github.event_name == 'workflow_dispatch')", rel)
	}

	prSteps := decodeSteps(prJob)
	assertSetupHarness(t, rel, "pr", prSteps)
	prScripts := jobRunScripts(prJob)

	// The PR gate selects checks from changed paths: it computes a plan with
	// scripts/changed-checks.mjs --json and runs the unified `make gate` entry
	// instead of unconditionally running the full `make check` +
	// `make test-contract` ladder (main-verify keeps the full `make verify`).
	if !strings.Contains(prScripts, "changed-checks.mjs") || !strings.Contains(prScripts, "--json") {
		t.Errorf("%s PR job: must compute the changed-path check plan with `scripts/changed-checks.mjs --json`", rel)
	}
	if !strings.Contains(prScripts, "make gate") {
		t.Errorf("%s PR job: must run the unified `make gate` entry", rel)
	}
	if strings.Contains(prScripts, "make check") {
		t.Errorf("%s PR job: must not unconditionally run the full `make check` (the changed-path plan runs via `make gate`)", rel)
	}
	if strings.Contains(prScripts, "make test-contract") {
		t.Errorf("%s PR job: must not unconditionally run `make test-contract` (the changed-path plan runs via `make gate`)", rel)
	}
	if strings.Contains(prScripts, "make verify") {
		t.Errorf("%s PR job: must not run the full `make verify` (that is main-verify)", rel)
	}
	if !strings.Contains(prScripts, "umask 022") {
		t.Errorf("%s PR job: must run checks with umask 022", rel)
	}

	// make gate diffs the PR against origin/main, so the checkout needs full
	// history (fetch-depth: 0).
	prCheckout, ok := findStep(prSteps, func(s workflowStep) bool { return usesAction(s, "actions/checkout") })
	if !ok {
		t.Errorf("%s PR job: missing actions/checkout@v4", rel)
	} else if fd := scalarString(mapGet(prCheckout.with, "fetch-depth")); fd != "0" {
		t.Errorf("%s PR job: checkout fetch-depth = %q, want 0 (make gate diffs against origin/main)", rel, fd)
	}

	// The changed-path plan can still select `make check`, whose helper
	// self-tests need sqlite3; keep the sqlite3 CLI provisioned for every PR.
	prHasSQLite := false
	for _, s := range prSteps {
		if strings.Contains(s.run, "sqlite3") {
			prHasSQLite = true
		}
	}
	if !prHasSQLite {
		t.Errorf("%s PR job: must install sqlite3 CLI (a planned make check runs sqlite3-backed helper tests)", rel)
	}

	// e2e dependencies (npm ci + Playwright Chromium) and the hub binary build
	// are prepared only when the plan includes an e2e check, keyed off the plan
	// step output (e2e PR gates need bin/agent-groups, not just browsers).
	e2eNPM, e2ePlaywright, e2eBuild := false, false, false
	for _, s := range prSteps {
		if !strings.Contains(s.ifCond, "steps.plan.outputs.needs_e2e") {
			continue
		}
		if strings.Contains(s.run, "npm ci") {
			e2eNPM = true
		}
		if strings.Contains(s.run, "playwright install") && strings.Contains(s.run, "chromium") {
			e2ePlaywright = true
		}
		if strings.Contains(s.run, "make build") {
			e2eBuild = true
		}
	}
	if !e2eNPM || !e2ePlaywright {
		t.Errorf("%s PR job: e2e dependency install (npm ci + Playwright Chromium) must be conditional on the plan (steps.plan.outputs.needs_e2e)", rel)
	}
	if !e2eBuild {
		t.Errorf("%s PR job: hub binary build (make build) must run when the plan includes an e2e check (conditional on steps.plan.outputs.needs_e2e)", rel)
	}

	mainSteps := decodeSteps(mainJob)
	assertSetupHarness(t, rel, "main", mainSteps)
	assertE2EEnvironment(t, rel, "main", mainSteps)
	mainScripts := jobRunScripts(mainJob)
	if !strings.Contains(mainScripts, "make verify") {
		t.Errorf("%s main-verify job: must run `make verify`", rel)
	}
	if !strings.Contains(mainScripts, "umask 022") {
		t.Errorf("%s main-verify job: must run verify with umask 022", rel)
	}
}

func TestReleaseWorkflowGatesDeploy(t *testing.T) {
	const rel = ".github/workflows/release.yml"
	doc, _ := loadWorkflowYAML(t, rel)
	assertReadOnlyPermissions(t, rel, doc)

	// Release train (#3): a v* tag push and a manual workflow_dispatch both run
	// the pipeline automatically, and every release run shares one non-cancelling
	// deploy lock so at most one production deploy is in flight at a time.
	onNode := mapGet(doc, "on")
	if onNode == nil {
		t.Fatalf("%s: missing on: trigger", rel)
	}
	if mapGet(onNode, "workflow_dispatch") == nil {
		t.Errorf("%s: missing workflow_dispatch trigger (manual dispatch shares the release train)", rel)
	}
	pushNode := mapGet(onNode, "push")
	if pushNode == nil {
		t.Fatalf("%s: missing on.push (v* tag trigger)", rel)
	}
	if tags := stringList(mapGet(pushNode, "tags")); len(tags) == 0 || tags[0] != "v*" {
		t.Errorf("%s: on.push.tags = %v, want [v*]", rel, tags)
	}
	conc := mapGet(doc, "concurrency")
	if conc == nil {
		t.Fatalf("%s: missing top-level concurrency (one production deploy at a time)", rel)
	}
	if g := scalarString(mapGet(conc, "group")); g != "agent-groups-deploy" {
		t.Errorf("%s: concurrency.group = %q, want agent-groups-deploy (tag and workflow_dispatch share one deploy lock)", rel, g)
	}
	if c := scalarString(mapGet(conc, "cancel-in-progress")); c != "false" {
		t.Errorf("%s: concurrency.cancel-in-progress = %q, want false (never cancel an in-flight production deploy)", rel, c)
	}

	jobs := workflowJobs(t, doc)
	assertJobsHaveTimeout(t, rel, jobs)

	deploy, ok := jobs["deploy"]
	if !ok {
		t.Fatalf("%s: missing deploy job", rel)
	}

	// Deploy must run inside a protected environment (repo admins configure
	// required reviewers on it in Settings -> Environments).
	envNode := mapGet(deploy, "environment")
	envName := ""
	if envNode != nil {
		if envNode.Kind == yaml.ScalarNode {
			envName = envNode.Value
		} else if envNode.Kind == yaml.MappingNode {
			envName = scalarString(mapGet(envNode, "name"))
		}
	}
	if envName != "production" {
		t.Errorf("%s deploy job: environment = %q, want \"production\"", rel, envName)
	}

	// needs closure of deploy must include ancestry (branch/tag provenance),
	// verify (same-SHA full ladder), and build (artifact producer).
	closure := map[string]bool{}
	var visit func(job string)
	visit = func(job string) {
		if closure[job] {
			return
		}
		closure[job] = true
		j, ok := jobs[job]
		if !ok {
			t.Errorf("%s: needs references unknown job %q", rel, job)
			return
		}
		for _, dep := range stringList(mapGet(j, "needs")) {
			visit(dep)
		}
	}
	for _, dep := range stringList(mapGet(deploy, "needs")) {
		visit(dep)
	}
	for _, want := range []string{"ancestry", "verify", "build"} {
		if !closure[want] {
			t.Errorf("%s: deploy must depend (directly or transitively) on %q; needs closure = %v", rel, want, closure)
		}
	}

	// Ancestry gate: fetch origin/main and check the commit is an ancestor;
	// SHA passed via env (never interpolated in run:).
	ancestry, ok := jobs["ancestry"]
	if !ok {
		t.Fatalf("%s: missing ancestry job", rel)
	}
	ancestrySteps := decodeSteps(ancestry)
	co, ok := findStep(ancestrySteps, func(s workflowStep) bool { return usesAction(s, "actions/checkout") })
	if !ok {
		t.Errorf("%s ancestry job: missing actions/checkout@v4", rel)
	} else if fd := scalarString(mapGet(co.with, "fetch-depth")); fd != "0" {
		t.Errorf("%s ancestry job: checkout fetch-depth = %q, want 0 (full history for merge-base)", rel, fd)
	}
	ancestryScript := jobRunScripts(ancestry)
	for _, want := range []string{"git fetch", "merge-base --is-ancestor", "origin/main", "TARGET_SHA"} {
		if !strings.Contains(ancestryScript, want) {
			t.Errorf("%s ancestry job: script must contain %q", rel, want)
		}
	}
	ancestryStepOK := false
	for _, s := range ancestrySteps {
		if strings.Contains(s.run, "merge-base --is-ancestor") {
			if got := scalarString(mapGet(s.env, "TARGET_SHA")); got != "${{ github.sha }}" {
				t.Errorf("%s ancestry job: TARGET_SHA env = %q, want ${{ github.sha }}", rel, got)
			} else {
				ancestryStepOK = true
			}
		}
	}
	if !ancestryStepOK {
		t.Errorf("%s ancestry job: merge-base step must pass TARGET_SHA via env", rel)
	}

	// Verify gate: full `make verify` on the same commit with complete env.
	verify, ok := jobs["verify"]
	if !ok {
		t.Fatalf("%s: missing verify job", rel)
	}
	verifySteps := decodeSteps(verify)
	assertSetupHarness(t, rel, "verify", verifySteps)
	assertE2EEnvironment(t, rel, "verify", verifySteps)
	verifyScript := jobRunScripts(verify)
	if !strings.Contains(verifyScript, "make verify") {
		t.Errorf("%s verify job: must run `make verify`", rel)
	}
	if !strings.Contains(verifyScript, "umask 022") {
		t.Errorf("%s verify job: must run verify with umask 022", rel)
	}

	// Same-commit checkouts and same-commit build artifact consumed by deploy.
	for _, name := range []string{"ancestry", "verify", "build", "deploy"} {
		job := jobs[name]
		steps := decodeSteps(job)
		checkout, ok := findStep(steps, func(s workflowStep) bool { return usesAction(s, "actions/checkout") })
		if !ok {
			t.Errorf("%s job %s: missing actions/checkout@v4", rel, name)
			continue
		}
		if got := scalarString(mapGet(checkout.with, "ref")); got != "${{ github.sha }}" {
			t.Errorf("%s job %s: checkout ref = %q, want ${{ github.sha }}", rel, name, got)
		}
	}

	build, ok := jobs["build"]
	if !ok {
		t.Fatalf("%s: missing build job", rel)
	}
	buildSteps := decodeSteps(build)
	upload, ok := findStep(buildSteps, func(s workflowStep) bool { return usesAction(s, "actions/upload-artifact") })
	if !ok {
		t.Fatalf("%s build job: must upload the built artifact with actions/upload-artifact@v4", rel)
	}
	artifactName := scalarString(mapGet(upload.with, "name"))
	if artifactName == "" {
		t.Errorf("%s build job: upload-artifact must have a name", rel)
	}
	if paths := scalarString(mapGet(upload.with, "path")); !strings.Contains(paths, "bin/agent-groups") {
		t.Errorf("%s build job: upload-artifact path must include bin/agent-groups, got %q", rel, paths)
	}

	deploySteps := decodeSteps(deploy)
	download, ok := findStep(deploySteps, func(s workflowStep) bool { return usesAction(s, "actions/download-artifact") })
	if !ok {
		t.Fatalf("%s deploy job: must download the built artifact with actions/download-artifact@v4", rel)
	}
	if got := scalarString(mapGet(download.with, "name")); got != artifactName {
		t.Errorf("%s deploy job: downloads artifact %q, build uploads %q", rel, got, artifactName)
	}
	deployScript := jobRunScripts(deploy)
	if strings.Contains(deployScript, "make build") {
		t.Errorf("%s deploy job: must deploy the built artifact, not rebuild in the deploy job", rel)
	}
	for _, want := range []string{"sha256sum -c", "dist/release-sha.txt", "scripts/deploy.sh"} {
		if !strings.Contains(deployScript, want) {
			t.Errorf("%s deploy job: script must contain %q (same-SHA artifact verification)", rel, want)
		}
	}
	if !strings.Contains(deployScript, "VERSION_LABEL") {
		t.Errorf("%s deploy job: version label must come from build outputs via env", rel)
	}

	// Deploy secrets are scoped to the deploy job only.
	for name, job := range jobs {
		if name == "deploy" {
			continue
		}
		if jobContainsSubstring(job, "${{ secrets.") {
			t.Errorf("%s job %s must not reference repository secrets", rel, name)
		}
	}
	if !jobContainsSubstring(deploy, "${{ secrets.DEPLOY_SSH_KEY }}") ||
		!jobContainsSubstring(deploy, "${{ secrets.DEPLOY_KNOWN_HOSTS }}") {
		t.Errorf("%s deploy job: must configure deploy SSH from repository secrets", rel)
	}

	// A failed tag is spent: ancestry/verify/build failures must say so on the
	// run summary so nobody reruns or re-pushes the same tag.
	for _, name := range []string{"ancestry", "verify", "build"} {
		steps := decodeSteps(jobs[name])
		if _, ok := findStep(steps, func(s workflowStep) bool {
			return s.ifCond == "failure()" &&
				strings.Contains(s.run, "GITHUB_STEP_SUMMARY") &&
				strings.Contains(s.run, "不复用")
		}); !ok {
			t.Errorf("%s %s job: missing failure() step that marks the failed tag as not reusable on the run summary", rel, name)
		}
	}
	// The deploy job records the release-train outcome even when the deploy
	// failed: success means the tag auto-deployed, failure means the tag is
	// spent (do not reuse it) while the release record artifact is still saved.
	if _, ok := findStep(deploySteps, func(s workflowStep) bool {
		return s.ifCond == "always()" &&
			strings.Contains(s.run, "GITHUB_STEP_SUMMARY") &&
			strings.Contains(s.run, "不复用")
	}); !ok {
		t.Errorf("%s deploy job: missing if: always() release-train outcome step (success summary / failed tag not reusable)", rel)
	}
}

// TestReleaseWorkflowRetainsReleaseRecord guards the release-record wiring
// added for issue #3 (T3c):
//   - the deploy step tees scripts/deploy.sh output to deploy.log with
//     pipefail so a failed deploy still leaves the log and its exit code;
//   - an `if: always()` step runs scripts/release-record.sh, appends the
//     Markdown to $GITHUB_STEP_SUMMARY and uploads a release-record-<version>
//     artifact;
//   - version/commit/runUrl are passed via env: (no ${{ }} in run:);
//   - the verify log is downloaded best-effort (continue-on-error), so a
//     missing artifact degrades verify evidence to 未知/未验证 without
//     blocking the deploy.
func TestReleaseWorkflowRetainsReleaseRecord(t *testing.T) {
	const rel = ".github/workflows/release.yml"
	doc, _ := loadWorkflowYAML(t, rel)
	jobs := workflowJobs(t, doc)

	deploy, ok := jobs["deploy"]
	if !ok {
		t.Fatalf("%s: missing deploy job", rel)
	}
	steps := decodeSteps(deploy)

	// Deploy step: tee output to deploy.log and keep deploy.sh's exit code.
	deployStep, ok := findStep(steps, func(s workflowStep) bool {
		return strings.Contains(s.run, "scripts/deploy.sh")
	})
	if !ok {
		t.Fatalf("%s deploy job: missing step running scripts/deploy.sh", rel)
	}
	for _, want := range []string{"pipefail", "tee deploy.log"} {
		if !strings.Contains(deployStep.run, want) {
			t.Errorf("%s deploy job: deploy step must contain %q (tee deploy.log with pipefail keeps log + exit code)", rel, want)
		}
	}

	// Release record step: always() runs the generator and writes the summary.
	recordStep, ok := findStep(steps, func(s workflowStep) bool {
		return strings.Contains(s.run, "scripts/release-record.sh")
	})
	if !ok {
		t.Fatalf("%s deploy job: missing step running scripts/release-record.sh", rel)
	}
	if recordStep.ifCond != "always()" {
		t.Errorf("%s deploy job: release-record step if = %q, want always()", rel, recordStep.ifCond)
	}
	for _, want := range []string{
		"--deploy-log deploy.log",
		"--build-info dist/build-info.json",
		"--run-url \"$RUN_URL\"",
		"--out-dir dist/release-record",
		"GITHUB_STEP_SUMMARY",
	} {
		if !strings.Contains(recordStep.run, want) {
			t.Errorf("%s deploy job: release-record step script must contain %q", rel, want)
		}
	}
	// Version/commit/runUrl must come through env:, never ${{ }} in run:.
	for _, key := range []string{"VERSION_LABEL", "TARGET_SHA", "RUN_URL"} {
		if scalarString(mapGet(recordStep.env, key)) == "" {
			t.Errorf("%s deploy job: release-record step must pass %s via env:", rel, key)
		}
	}

	// Verify log is best-effort: downloaded but must not block the deploy.
	verifyLogDownload, ok := findStep(steps, func(s workflowStep) bool {
		return usesAction(s, "actions/download-artifact") &&
			scalarString(mapGet(s.with, "name")) == "release-verify-log"
	})
	if !ok {
		t.Errorf("%s deploy job: must download release-verify-log for verify.logSha256", rel)
	} else if verifyLogDownload.continueOnError != "true" {
		t.Errorf("%s deploy job: release-verify-log download must set continue-on-error: true so a missing log cannot block deploy", rel)
	}
	if !strings.Contains(recordStep.run, "--verify-log") {
		t.Errorf("%s deploy job: release-record step must pass --verify-log when the verify log is available", rel)
	}

	// Release record artifact must be uploaded even when the deploy failed.
	uploadStep, ok := findStep(steps, func(s workflowStep) bool {
		return usesAction(s, "actions/upload-artifact") &&
			strings.Contains(scalarString(mapGet(s.with, "name")), "release-record")
	})
	if !ok {
		t.Fatalf("%s deploy job: must upload release-record artifact", rel)
	}
	if uploadStep.ifCond != "always()" {
		t.Errorf("%s deploy job: release-record upload if = %q, want always()", rel, uploadStep.ifCond)
	}
	if name := scalarString(mapGet(uploadStep.with, "name")); !strings.Contains(name, "release-record-") {
		t.Errorf("%s deploy job: release-record artifact name = %q, want release-record-<version>", rel, name)
	}
	if path := scalarString(mapGet(uploadStep.with, "path")); !strings.Contains(path, "dist/release-record") {
		t.Errorf("%s deploy job: release-record upload path = %q, want dist/release-record/", rel, path)
	}
}
