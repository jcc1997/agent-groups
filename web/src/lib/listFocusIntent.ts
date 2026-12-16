// One-shot intent: a leader list item was clicked, so the destination split
// should keep the list focused (narrow) instead of opening the room.
let pending = false

export function markListFocusPending(): void {
  pending = true
}

export function consumeListFocusPending(): boolean {
  const value = pending
  pending = false
  return value
}
