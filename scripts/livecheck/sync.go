package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

func parseSkillFilter(s string) map[string]bool {
	out := map[string]bool{}
	for _, part := range strings.Split(s, ",") {
		if id := strings.TrimSpace(part); id != "" {
			out[id] = true
		}
	}
	return out
}

// runSyncSkills is the only mutating path in this command. Without --apply it
// just prints the plan (dry-run). With --apply it PATCHes only the drifted
// platform skill bodies (body only; engine publishes per the production rules)
// and verifies the result by re-reading the live list.
func runSyncSkills(args []string) int {
	fs := flag.NewFlagSet("sync-skills", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cf := addCommonFlags(fs)
	apply := fs.Bool("apply", false, "actually PATCH drifted platform skills (default: dry-run)")
	only := fs.String("skill", "", "comma-separated skill ids to restrict (default: all repo builtin skills)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "livecheck sync-skills: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	repoRoot, err := cf.repo()
	if err != nil {
		fmt.Fprintln(os.Stderr, "livecheck sync-skills:", err)
		return 2
	}
	client, err := cf.client()
	if err != nil {
		fmt.Fprintln(os.Stderr, "livecheck sync-skills:", err)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	repoSkills, err := loadRepoSkills(repoRoot)
	if err != nil {
		fmt.Fprintln(os.Stderr, "livecheck sync-skills: load repo skills:", err)
		return 2
	}
	liveSkills, err := client.listSkills(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "livecheck sync-skills: list live skills:", err)
		return 2
	}
	filter := parseSkillFilter(*only)
	known := make(map[string]bool, len(repoSkills))
	for _, r := range repoSkills {
		known[r.ID] = true
	}
	for id := range filter {
		if !known[id] {
			fmt.Fprintf(os.Stderr, "livecheck sync-skills: unknown --skill %q (not a repo builtin skill)\n", id)
			return 2
		}
	}
	all := compareSkillBodies(repoSkills, liveSkills)
	drifted := make([]skillComparison, 0)
	for _, r := range all {
		if len(filter) > 0 && !filter[r.ID] {
			continue
		}
		if !r.OK {
			drifted = append(drifted, r)
		}
	}

	fmt.Printf("livecheck sync-skills: hub=%s apply=%v\n", client.baseURL, *apply)
	if len(drifted) == 0 {
		fmt.Println("RESULT: no skill drift for the selected skills — nothing to PATCH")
		return 0
	}
	unsyncable := 0
	for _, r := range drifted {
		fmt.Printf("PLAN  PATCH /api/v1/skills/%s  repo=%dB sha256=%s  -> live=%dB sha256=%s  (%s)\n",
			r.ID, r.RepoBytes, r.RepoSHA, r.LiveBytes, r.LiveSHA, r.Note)
		bad := false
		if r.RepoBody == "" {
			bad = true
			fmt.Printf("      cannot sync %s: no repo body\n", r.ID)
		}
		if r.LiveMissing {
			bad = true
			fmt.Printf("      cannot sync %s: live skill missing (PATCH cannot create it; create the platform skill first)\n", r.ID)
		}
		if r.LiveKind != "" && r.LiveKind != "platform" {
			bad = true
			fmt.Printf("      cannot sync %s: live createdByKind=%q (sync-skills only PATCHes platform skills)\n", r.ID, r.LiveKind)
		}
		if bad {
			unsyncable++
		}
	}
	if !*apply {
		fmt.Println("DRY-RUN: nothing sent. Re-run with --apply to PATCH these skill bodies.")
		if unsyncable > 0 {
			return 1
		}
		return 0
	}
	if unsyncable > 0 {
		fmt.Fprintln(os.Stderr, "livecheck sync-skills: refusing --apply: unsyncable drift (missing live skill / non-platform live skill / no repo body) — see PLAN lines")
		return 1
	}

	failed := 0
	for _, r := range drifted {
		updated, err := client.patchSkillBody(ctx, r.ID, r.RepoBody)
		if err != nil {
			failed++
			fmt.Fprintf(os.Stderr, "PATCH FAILED %s: %v\n", r.ID, err)
			continue
		}
		fmt.Printf("PATCHED %s body_sha256=%s updated_at=%s\n", r.ID, r.RepoSHA, updated.UpdatedAt)
	}
	// Verify by re-reading: the same compare must now be clean.
	after, err := client.listSkills(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "livecheck sync-skills: verify read failed:", err)
		return 1
	}
	remaining := 0
	for _, r := range compareSkillBodies(repoSkills, after) {
		if len(filter) > 0 && !filter[r.ID] {
			continue
		}
		if !r.OK {
			remaining++
			fmt.Printf("VERIFY DRIFT %s: %s (live_sha256=%s)\n", r.ID, r.Note, r.LiveSHA)
		}
	}
	if failed > 0 || remaining > 0 {
		fmt.Printf("RESULT: FAILED — %d PATCH error(s), %d remaining drift(s)\n", failed, remaining)
		return 1
	}
	fmt.Println("RESULT: OK — all selected skill bodies now match the repo")
	fmt.Println("Next: verify skill.publish audit rows, then run `livecheck check`.")
	return 0
}

// runPlaybookPayload is retired: since 2026-12-29 the Hub project Playbook is
// the single authoritative source and repo docs/project/playbook.md is only a
// short pointer page (docs/information-architecture.md §3–§5.4), so there is
// no canonical repo text to build a kb_write payload from.
func runPlaybookPayload(args []string) int {
	fs := flag.NewFlagSet("playbook-payload", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	fmt.Fprintln(os.Stderr, "livecheck playbook-payload: retired — the Hub project Playbook is the single authoritative source; repo docs/project/playbook.md is a pointer page. Update the Hub Playbook in Hub (playbook_update), not from repo text.")
	return 2
}
