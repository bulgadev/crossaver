// Package protocol defines the JSON messages between devices and the server.
// docs/protocol.md describes the same messages for client authors; keep
// the two in step.
package protocol

import "github.com/bulgadev/crossaver/internal/manifest"

// Version is bumped on any incompatible change. Clients send it in the
// X-Crossaver-Protocol header and the server refuses versions it does not
// speak.
const Version = 1

// Header names.
const (
	HeaderProtocol = "X-Crossaver-Protocol"
)

// Info is the answer to GET /api/v1/info, which needs no token.
type Info struct {
	Server   string `json:"server"`
	Version  string `json:"version"`
	Protocol int    `json:"protocol"`
}

// PairRequest starts pairing. Kind is "switch", "wiiu", "agent" or "android".
type PairRequest struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// PairResponse carries the code to show the user and the secret to poll
// with.
type PairResponse struct {
	Code       string `json:"code"`
	PollSecret string `json:"poll_secret"`
	ExpiresIn  int    `json:"expires_in"` // seconds
	Interval   int    `json:"interval"`   // seconds between polls
	// LinkURL opens the panel's approval page with the code filled in
	// (RFC 8628's verification_uri_complete). Clients open it in a browser
	// or show it as a QR code. Added in server 0.2; older servers omit it.
	LinkURL string `json:"link_url,omitempty"`
}

// PollRequest asks whether the user approved the code.
type PollRequest struct {
	PollSecret string `json:"poll_secret"`
}

// PollResponse is "pending" until approval, then "approved" with the token.
type PollResponse struct {
	Status   string `json:"status"`
	Token    string `json:"token,omitempty"`
	DeviceID int64  `json:"device_id,omitempty"`
}

// Profile is a user profile on the device, as the device names it.
type Profile struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
}

// ProfilesRequest reports the device's profiles.
type ProfilesRequest struct {
	Profiles []Profile `json:"profiles"`
}

// ProfileState tells the device which of its profiles are bound.
type ProfileState struct {
	ID     string `json:"id"`
	Bound  bool   `json:"bound"`
	Player string `json:"player,omitempty"`
}

// ProfilesResponse answers ProfilesRequest.
type ProfilesResponse struct {
	Profiles []ProfileState `json:"profiles"`
}

// SyncRequest is sent for one game and one profile, to /sync to get a plan
// and to /commit after uploading blobs.
type SyncRequest struct {
	Game        string           `json:"game"` // "switch:0100F2C0115B6000"
	Title       string           `json:"title,omitempty"`
	Profile     string           `json:"profile"`
	GameVersion string           `json:"game_version,omitempty"`
	Manifest    []manifest.Entry `json:"manifest"`
}

// Actions, as strings on the wire. The first five come from syncrule.
const (
	ActionNone     = "none"
	ActionPush     = "push"
	ActionPull     = "pull"
	ActionConflict = "conflict"
	ActionWait     = "wait"
	// ActionUnbound: the profile is not linked to a player in the panel.
	ActionUnbound = "unbound"
)

// SyncResponse is the plan.
type SyncResponse struct {
	Action string `json:"action"`
	Line   int64  `json:"line,omitempty"`
	// Missing lists blob hashes to upload before /commit (push, conflict).
	Missing []string `json:"missing,omitempty"`
	// Snapshot is the snapshot to write (pull), with its manifest.
	Snapshot *Snapshot `json:"snapshot,omitempty"`
}

// Snapshot describes a stored snapshot.
type Snapshot struct {
	ID          int64            `json:"id"`
	ContentHash string           `json:"content_hash"`
	GameVersion string           `json:"game_version,omitempty"`
	CreatedAt   int64            `json:"created_at"`
	Manifest    []manifest.Entry `json:"manifest,omitempty"`
}

// CommitResponse says what /commit stored. Action is push, conflict or
// none.
type CommitResponse struct {
	Action   string    `json:"action"`
	Snapshot *Snapshot `json:"snapshot,omitempty"`
}

// AckRequest confirms a pull was written.
type AckRequest struct {
	Profile     string `json:"profile"`
	Line        int64  `json:"line"`
	Snapshot    int64  `json:"snapshot"`
	ContentHash string `json:"content_hash"`
}

// LinesResponse answers GET /api/v1/lines?profile=<id>: the games that
// already have a save for the profile's player, so a device can pull games
// it has never synced. An unbound profile gets an empty list.
type LinesResponse struct {
	Lines []LineInfo `json:"lines"`
}

// LineInfo is one game with a save on the server.
type LineInfo struct {
	Game  string    `json:"game"`
	Title string    `json:"title,omitempty"`
	Head  *Snapshot `json:"head,omitempty"`
}

// Error codes, in Error.Code.
const (
	ErrBadRequest   = "bad_request"
	ErrUnauthorized = "unauthorized"
	ErrNotFound     = "not_found"
	ErrMissingBlobs = "missing_blobs" // Error.Missing lists them
	ErrRetry        = "retry"         // the line changed; call /sync again
	ErrProtocol     = "protocol"      // unsupported protocol version
	ErrTooLarge     = "too_large"     // a blob over the size limit, or the account's storage is full
	ErrRateLimited  = "rate_limited"  // too many requests; try again later
	ErrInternal     = "internal"
)

// Error is the body of every non-2xx response.
type Error struct {
	Code    string   `json:"code"`
	Message string   `json:"message"`
	Missing []string `json:"missing,omitempty"`
}
