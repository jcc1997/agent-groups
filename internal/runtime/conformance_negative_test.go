package runtime

// R1 negative controls and gate checks. These make the conformance assertions
// non-vacuous: a simulated "second turn spawns a new process", a silent steer
// downgrade, overlapping single-agent turns, or a missing/fake matrix row must
// each be rejected. They also pin the normal production capability list
// (shared.Runtimes) to the five real runtimes and exclude fake.

import (
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestRuntimeConformanceNegativeControls(t *testing.T) {
	t.Run("second_turn_new_process_is_detected", func(t *testing.T) {
		if err := validateProcessReuse(4242, 4242); err != nil {
			t.Fatalf("same pid should pass the process-reuse check: %v", err)
		}
		err := validateProcessReuse(4242, 4243)
		if err == nil {
			t.Fatal("a second turn that runs in a different vendor process must fail the process-reuse check")
		}
		if !strings.Contains(err.Error(), "vendor process changed") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("silent_steer_downgrade_is_detected", func(t *testing.T) {
		if err := validateSteerOutcome(conformanceSteerNative, ModeSteer, ModeSteer, 1, 1); err != nil {
			t.Fatalf("native mid-turn steer should pass: %v", err)
		}
		// Native steer capability reported, but the turn was silently downgraded
		// to a followup turn: applied mode is followup.
		if err := validateSteerOutcome(conformanceSteerNative, ModeSteer, ModeFollowup, 1, 1); err == nil {
			t.Fatal("a native steer that came back applied=followup must fail (silent downgrade)")
		}
		// Or it reports applied=steer but starts an extra turn instead of joining
		// the active one.
		if err := validateSteerOutcome(conformanceSteerNative, ModeSteer, ModeSteer, 1, 2); err == nil {
			t.Fatal("a steer that starts an extra turn must fail (silent downgrade)")
		}
		// An explicitly declared degradation must be reported back as followup.
		if err := validateSteerOutcome(conformanceSteerDegraded, ModeSteer, ModeFollowup, 1, 1); err != nil {
			t.Fatalf("explicit degraded mode should pass: %v", err)
		}
	})

	t.Run("overlapping_agent_turns_are_detected", func(t *testing.T) {
		good := []Event{{Type: EventTurnStarted}, {Type: EventTurnFinished}, {Type: EventStatus}, {Type: EventTurnStarted}, {Type: EventTurnFinished}}
		if err := validateTurnSequence(conformanceTurnEvents(good)); err != nil {
			t.Fatalf("alternating started/finished sequence should pass: %v", err)
		}
		overlap := []Event{{Type: EventTurnStarted}, {Type: EventTurnStarted}, {Type: EventTurnFinished}, {Type: EventTurnFinished}}
		if err := validateTurnSequence(conformanceTurnEvents(overlap)); err == nil {
			t.Fatal("two starts before a finish (overlapping turns for one agent) must fail")
		}
		dangling := []Event{{Type: EventTurnStarted}}
		if err := validateTurnSequence(conformanceTurnEvents(dangling)); err == nil {
			t.Fatal("a turn.started without turn.finished must fail")
		}
	})

	t.Run("missing_stage_or_runtime_row_fails", func(t *testing.T) {
		base := loadConformanceMatrix(t)
		production := shared.Runtimes()
		if err := validateConformanceMatrix(base, production); err != nil {
			t.Fatalf("the shipped conformance matrix must be valid: %v", err)
		}

		missingStage := cloneConformanceMatrix(base)
		missingStage.Stages = missingStage.Stages[:len(missingStage.Stages)-1]
		if err := validateConformanceMatrix(missingStage, production); err == nil {
			t.Fatal("a matrix missing a required contract stage must fail, not silently skip")
		}

		missingRow := cloneConformanceMatrix(base)
		missingRow.Runtimes = missingRow.Runtimes[:len(missingRow.Runtimes)-1]
		if err := validateConformanceMatrix(missingRow, production); err == nil {
			t.Fatal("a matrix missing a production runtime row must fail, not silently skip")
		}

		noEvidence := cloneConformanceMatrix(base)
		noEvidence.Runtimes[0].Evidence = ""
		if err := validateConformanceMatrix(noEvidence, production); err == nil {
			t.Fatal("a matrix row without evidence provenance must fail")
		}

		realCLI := cloneConformanceMatrix(base)
		realCLI.Runtimes[0].Provenance = "real_cli"
		if err := validateConformanceMatrix(realCLI, production); err == nil {
			t.Fatal("a row claiming real_cli evidence must fail this simulated suite")
		}
	})

	t.Run("fake_in_matrix_fails", func(t *testing.T) {
		base := loadConformanceMatrix(t)
		withFake := cloneConformanceMatrix(base)
		fakeRow := withFake.Runtimes[0]
		fakeRow.Runtime = "fake"
		withFake.Runtimes = append(withFake.Runtimes, fakeRow)
		if err := validateConformanceMatrix(withFake, shared.Runtimes()); err == nil {
			t.Fatal("the conformance matrix must reject a fake runtime row")
		}
		if err := validateConformanceMatrix(base, append(shared.Runtimes(), "fake")); err == nil {
			t.Fatal("a production capability list including fake must fail")
		}
	})
}

// TestRuntimeConformanceProductionCapabilityList pins the normal production
// capability list (shared.Runtimes, used by hub meta / detector) to the five
// real runtimes: fake is a dev/E2E-only runtime and must not appear.
func TestRuntimeConformanceProductionCapabilityList(t *testing.T) {
	production := shared.Runtimes()
	want := map[string]bool{"claude": true, "codex": true, "pi": true, "dsh": true, "opencode": true}
	if len(production) != len(want) {
		t.Fatalf("shared.Runtimes() = %v, want exactly the five production runtimes", production)
	}
	for _, rt := range production {
		if rt == "fake" {
			t.Fatalf("shared.Runtimes() must exclude fake: %v", production)
		}
		if !want[rt] {
			t.Errorf("shared.Runtimes() has unexpected runtime %q", rt)
		}
		delete(want, rt)
	}
	for rt := range want {
		t.Errorf("shared.Runtimes() is missing production runtime %q", rt)
	}

	matrix := loadConformanceMatrix(t)
	if err := validateConformanceMatrix(matrix, production); err != nil {
		t.Fatalf("conformance matrix does not match the production capability list: %v", err)
	}
}

func cloneConformanceMatrix(m *conformanceMatrix) *conformanceMatrix {
	out := *m
	out.Stages = append([]string(nil), m.Stages...)
	out.KnownGaps = append([]string(nil), m.KnownGaps...)
	out.Runtimes = append([]conformanceMatrixRow(nil), m.Runtimes...)
	return &out
}
