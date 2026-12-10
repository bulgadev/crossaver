// Package syncer runs one sync of one save against the server: ask for a
// plan, then push, pull or stop. It is the Go twin of the console core's
// engine (console/core), and both follow docs/protocol.md.
package syncer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"

	"github.com/bulgadev/crossaver/internal/client"
	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/protocol"
	"github.com/bulgadev/crossaver/internal/savefs"
)

// Save is a save the engine can read and replace.
type Save interface {
	Manifest() (manifest.Manifest, error)
	Open(path string) (io.ReadCloser, error)
	Replace(m manifest.Manifest, fetch savefs.Fetcher) error
}

// Target is one save to sync.
type Target struct {
	Game        string // "switch:0100F2C0115B6000"
	Title       string
	Profile     string // the device's own id for the profile
	GameVersion string
	Save        Save
}

// Outcome is what a sync did, for logs and the UI.
type Outcome struct {
	Action   string // a protocol action
	Line     int64  // server line id, when known
	Snapshot int64  // snapshot pushed, branched or pulled; 0 if none
	Uploaded int    // blobs uploaded
}

// Engine syncs saves with one server.
type Engine struct {
	Client *client.Client
	Log    *slog.Logger
}

// attempts bounds retries when the line moves under us mid-sync.
const attempts = 3

// Sync brings one save in line with the server.
func (e *Engine) Sync(ctx context.Context, t Target) (Outcome, error) {
	for i := 0; i < attempts; i++ {
		out, err := e.once(ctx, t)
		if client.IsCode(err, protocol.ErrRetry) {
			continue
		}
		return out, err
	}
	return Outcome{}, fmt.Errorf("syncer: %s: line kept changing, gave up after %d tries", t.Game, attempts)
}

func (e *Engine) once(ctx context.Context, t Target) (Outcome, error) {
	local, err := t.Save.Manifest()
	if err != nil {
		return Outcome{}, fmt.Errorf("syncer: read save: %w", err)
	}
	req := protocol.SyncRequest{
		Game: t.Game, Title: t.Title, Profile: t.Profile,
		GameVersion: t.GameVersion, Manifest: local.Entries(),
	}
	plan, err := e.Client.Sync(ctx, req)
	if err != nil {
		return Outcome{}, err
	}

	switch plan.Action {
	case protocol.ActionNone, protocol.ActionWait, protocol.ActionUnbound:
		return Outcome{Action: plan.Action, Line: plan.Line}, nil

	case protocol.ActionPush, protocol.ActionConflict:
		uploaded, err := e.upload(ctx, t.Save, local, plan.Missing)
		if err != nil {
			return Outcome{}, err
		}
		res, err := e.Client.Commit(ctx, req)
		var cerr *client.Error
		if errors.As(err, &cerr) && cerr.Code == protocol.ErrMissingBlobs {
			// Another device's upload was still in flight when we planned,
			// or the server lost a blob. Upload what it names and try once
			// more.
			n, uerr := e.upload(ctx, t.Save, local, cerr.Missing)
			if uerr != nil {
				return Outcome{}, uerr
			}
			uploaded += n
			res, err = e.Client.Commit(ctx, req)
		}
		if err != nil {
			return Outcome{}, err
		}
		out := Outcome{Action: res.Action, Line: plan.Line, Uploaded: uploaded}
		if res.Snapshot != nil {
			out.Snapshot = res.Snapshot.ID
		}
		return out, nil

	case protocol.ActionPull:
		snap := plan.Snapshot
		if snap == nil {
			return Outcome{}, errors.New("syncer: pull without a snapshot")
		}
		want, err := manifest.New(snap.Manifest)
		if err != nil {
			return Outcome{}, fmt.Errorf("syncer: server sent a bad manifest: %w", err)
		}
		if want.Hash() != snap.ContentHash {
			return Outcome{}, errors.New("syncer: server manifest does not match its hash")
		}
		if err := t.Save.Replace(want, e.fetcher(ctx)); err != nil {
			return Outcome{}, fmt.Errorf("syncer: write save: %w", err)
		}
		// Read back what is on disk now. Only that is acknowledged, so a
		// write the filesystem silently mangled is never marked synced.
		got, err := t.Save.Manifest()
		if err != nil {
			return Outcome{}, err
		}
		if err := e.Client.Ack(ctx, protocol.AckRequest{
			Profile: t.Profile, Line: plan.Line, Snapshot: snap.ID, ContentHash: got.Hash(),
		}); err != nil {
			return Outcome{}, err
		}
		return Outcome{Action: plan.Action, Line: plan.Line, Snapshot: snap.ID}, nil

	default:
		return Outcome{}, fmt.Errorf("syncer: unknown action %q", plan.Action)
	}
}

func (e *Engine) upload(ctx context.Context, s Save, m manifest.Manifest, hashes []string) (int, error) {
	if len(hashes) == 0 {
		return 0, nil
	}
	byHash := map[string]manifest.Entry{}
	for _, entry := range m.Entries() {
		byHash[entry.SHA256] = entry
	}
	for _, h := range hashes {
		entry, ok := byHash[h]
		if !ok {
			return 0, fmt.Errorf("syncer: server asked for %s, which this save does not have", h)
		}
		f, err := s.Open(entry.Path)
		if err != nil {
			return 0, err
		}
		err = e.Client.PutBlob(ctx, h, f, entry.Size)
		f.Close()
		if err != nil {
			return 0, fmt.Errorf("syncer: upload %s: %w", entry.Path, err)
		}
	}
	return len(hashes), nil
}

// fetcher downloads blobs and fails the read if the bytes do not match the
// hash they were asked for.
func (e *Engine) fetcher(ctx context.Context) savefs.Fetcher {
	return func(h string) (io.ReadCloser, error) {
		body, err := e.Client.GetBlob(ctx, h)
		if err != nil {
			return nil, err
		}
		return &verifyingReader{rc: body, want: h, h: sha256.New()}, nil
	}
}

type verifyingReader struct {
	rc   io.ReadCloser
	want string
	h    hash.Hash
}

func (v *verifyingReader) Read(p []byte) (int, error) {
	n, err := v.rc.Read(p)
	v.h.Write(p[:n])
	if err == io.EOF && hex.EncodeToString(v.h.Sum(nil)) != v.want {
		return n, fmt.Errorf("syncer: blob %s arrived corrupted", v.want)
	}
	return n, err
}

func (v *verifyingReader) Close() error { return v.rc.Close() }
