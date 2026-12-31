package app

// Seq-order gate for pending deliveries (issue #11, frame criterion 3).
//
// Pending/dispatched rows must be resolved in seq order:
//   - a seq-ordered replay/drain pass stops at the first deferred
//     (transport-class) row instead of skipping ahead to a higher seq;
//   - a newer seq is never issued while an older pending row is undecided
//     (the drain pass reported remaining rows).
//
// Both directions are the same pure gate, shared by deliverChunkLocked /
// deliverSystemRowLocked / replayPendingForAgentLocked / drainPendingForAgent.

// mustStopSeqDrain reports whether a seq-ordered pass must stop after the row
// with this outcome: only a deferred (transport-class) row stops the pass, so
// no higher seq is attempted before it resolves.
func (c *deliveryCoordinator) mustStopSeqDrain(outcome replayOutcome) bool {
	return outcome == replayDeferred
}

// canIssueSeq reports whether a new seq may be issued after a seq-ordered
// pending drain finished with remaining (true when older pending/dispatched
// rows are still undelivered): an older pending row blocks any newer seq.
func (c *deliveryCoordinator) canIssueSeq(remaining bool) bool {
	return !remaining
}
