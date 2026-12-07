// Package syncrule decides what a device should do with one save line.
//
// It is a pure function of four facts: the content hash of the device's
// local save, the snapshot the device last synced (its base), the line's
// head, and whether the device has an open conflict on the line. The server
// calls it twice per push: once when the device asks, and again inside the
// transaction that commits the push, so two devices racing each other still
// get a consistent answer.
//
// The rules and the reasoning behind them are in docs/sync-rule.md.
package syncrule

import "github.com/bulgadev/crossaver/internal/manifest"

// Action is the server's answer to a device.
type Action string

const (
	// None: the device already holds the head.
	None Action = "none"
	// Push: the device has progress the server lacks, built on the head.
	Push Action = "push"
	// Pull: the head is newer than what the device has, and the device has
	// no progress of its own since its base.
	Pull Action = "pull"
	// Conflict: the device made progress on an old base. The server stores
	// the device's save as a branch and leaves the head alone.
	Conflict Action = "conflict"
	// Wait: the device has an open conflict and nothing new. It must leave
	// its save alone until the user picks a side.
	Wait Action = "wait"
)

// Snapshot is the part of a stored snapshot the rule needs.
type Snapshot struct {
	ID          int64
	ContentHash string
}

// Input is everything the decision depends on.
type Input struct {
	// Local is the content hash of the save on the device right now.
	// manifest.EmptyHash means the device has no save for the game.
	Local string
	// Base is the snapshot the device last synced, or nil.
	Base *Snapshot
	// Head is the line's current snapshot, or nil for a new line.
	Head *Snapshot
	// InConflict is true when the device's base is the branch of an open
	// conflict on this line.
	InConflict bool
}

// Decide returns the action for in. Rules are checked in order; the order is
// part of the specification.
func Decide(in Input) Action {
	localEmpty := in.Local == manifest.EmptyHash

	switch {
	// 1. New line: whoever has a save first defines it.
	case in.Head == nil && localEmpty:
		return None
	case in.Head == nil:
		return Push

	// 2. Already identical to the head, however the device got there.
	case in.Local == in.Head.ContentHash:
		return None

	// 3. Open conflict: hold still, unless the user kept playing, in which
	// case the new progress becomes the tip of the same branch.
	case in.InConflict && (localEmpty || in.Local == in.Base.ContentHash):
		return Wait
	case in.InConflict:
		return Conflict

	// 4. No save on the device: fetch the head. Nothing local to lose.
	case localEmpty:
		return Pull

	// 5. First sync of this line from this device, with its own progress.
	// We can't tell whether it is ahead or behind, so a person decides.
	case in.Base == nil:
		return Conflict

	// 6. Unchanged since the last sync, and the line moved on.
	case in.Local == in.Base.ContentHash:
		return Pull

	// 7. Changed since the last sync. Fast-forward if nobody else moved the
	// head in between, otherwise it's a conflict.
	case in.Base.ID == in.Head.ID:
		return Push
	default:
		return Conflict
	}
}
