package syncrule

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/bulgadev/crossaver/internal/manifest"
)

const empty = manifest.EmptyHash

func snap(id int64, hash string) *Snapshot { return &Snapshot{ID: id, ContentHash: hash} }

func TestDecideTable(t *testing.T) {
	tests := []struct {
		name string
		in   Input
		want Action
	}{
		{"new line, no save anywhere", Input{Local: empty}, None},
		{"new line, first upload", Input{Local: "a"}, Push},
		{"identical to head", Input{Local: "a", Base: snap(1, "a"), Head: snap(1, "a")}, None},
		{"identical to head without a base", Input{Local: "a", Head: snap(1, "a")}, None},
		{"identical to head reached another way", Input{Local: "b", Base: snap(1, "a"), Head: snap(3, "b")}, None},
		{"behind", Input{Local: "a", Base: snap(1, "a"), Head: snap(2, "b")}, Pull},
		{"ahead", Input{Local: "b", Base: snap(1, "a"), Head: snap(1, "a")}, Push},
		{"diverged", Input{Local: "c", Base: snap(1, "a"), Head: snap(2, "b")}, Conflict},
		{"joining with own progress", Input{Local: "c", Head: snap(2, "b")}, Conflict},
		{"joining with no save", Input{Local: empty, Head: snap(2, "b")}, Pull},
		{"save deleted locally", Input{Local: empty, Base: snap(1, "a"), Head: snap(1, "a")}, Pull},
		{"conflict open, untouched", Input{Local: "c", Base: snap(5, "c"), Head: snap(2, "b"), InConflict: true}, Wait},
		{"conflict open, save deleted", Input{Local: empty, Base: snap(5, "c"), Head: snap(2, "b"), InConflict: true}, Wait},
		{"conflict open, kept playing", Input{Local: "d", Base: snap(5, "c"), Head: snap(2, "b"), InConflict: true}, Conflict},
		{"conflict open, now matches head", Input{Local: "b", Base: snap(5, "c"), Head: snap(2, "b"), InConflict: true}, None},
	}
	for _, tt := range tests {
		if got := Decide(tt.in); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}
}

// The rest of this file runs the rule against a small model of the server
// and random device behaviour, and checks the two promises the project
// makes:
//
//   - No progress is lost: every save a device holds when it syncs is
//     stored on the server afterwards, and a pull never overwrites a save
//     the server doesn't have.
//   - Devices converge: once conflicts are resolved and nobody plays, every
//     device ends up holding the head.

type modelSnap struct {
	id      int64
	content string
	parents []int64
}

type modelServer struct {
	snaps     map[int64]*modelSnap
	head      int64 // 0 = no head
	stored    map[string]bool
	conflicts map[int]int64 // device -> branch tip
	nextID    int64
}

type modelDevice struct {
	local string
	base  int64 // 0 = none
}

func (s *modelServer) add(content string, parents ...int64) int64 {
	s.nextID++
	s.snaps[s.nextID] = &modelSnap{id: s.nextID, content: content, parents: parents}
	s.stored[content] = true
	return s.nextID
}

func (s *modelServer) input(dev int, d *modelDevice) Input {
	in := Input{Local: d.local}
	if d.base != 0 {
		in.Base = &Snapshot{ID: d.base, ContentHash: s.snaps[d.base].content}
	}
	if s.head != 0 {
		in.Head = &Snapshot{ID: s.head, ContentHash: s.snaps[s.head].content}
	}
	_, in.InConflict = s.conflicts[dev]
	return in
}

// sync applies one decision the way the real server and client do.
func (s *modelServer) sync(t *testing.T, dev int, d *modelDevice) Action {
	action := Decide(s.input(dev, d))
	switch action {
	case None:
		if d.local != empty {
			d.base = s.head
			delete(s.conflicts, dev) // the device converged by itself
		}
	case Push:
		var parents []int64
		if s.head != 0 {
			parents = []int64{s.head}
		}
		s.head = s.add(d.local, parents...)
		d.base = s.head
	case Pull:
		if d.local != empty && !s.stored[d.local] {
			t.Fatalf("device %d: pull would overwrite unsaved %q", dev, d.local)
		}
		d.local = s.snaps[s.head].content
		d.base = s.head
	case Conflict:
		var parents []int64
		if d.base != 0 {
			parents = []int64{d.base}
		}
		tip := s.add(d.local, parents...)
		s.conflicts[dev] = tip
		d.base = tip
	case Wait:
	}
	if d.local != empty && !s.stored[d.local] {
		t.Fatalf("device %d: after %s, %q is not stored", dev, action, d.local)
	}
	return action
}

// resolve picks one side of a device's conflict, like the web panel does:
// a new head with both the old head and the branch as parents.
func (s *modelServer) resolve(dev int, keepBranch bool) {
	tip := s.conflicts[dev]
	content := s.snaps[s.head].content
	if keepBranch {
		content = s.snaps[tip].content
	}
	s.head = s.add(content, s.head, tip)
	delete(s.conflicts, dev)
}

func TestModelNeverLosesProgress(t *testing.T) {
	for seed := int64(0); seed < 300; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			rng := rand.New(rand.NewSource(seed))
			s := &modelServer{snaps: map[int64]*modelSnap{}, stored: map[string]bool{}, conflicts: map[int]int64{}}
			devices := make([]*modelDevice, 2+rng.Intn(3))
			for i := range devices {
				devices[i] = &modelDevice{local: empty}
			}
			played := 0

			for step := 0; step < 200; step++ {
				i := rng.Intn(len(devices))
				d := devices[i]
				switch r := rng.Intn(10); {
				case r < 4: // play a session
					played++
					d.local = fmt.Sprintf("save-%d", played)
				case r < 9:
					s.sync(t, i, d)
				default: // the user resolves someone's conflict
					for dev := range s.conflicts {
						s.resolve(dev, rng.Intn(2) == 0)
						break
					}
				}
			}

			// Quiesce: nobody plays any more. Devices with unsynced progress
			// raise their conflicts on the first round; the user resolves
			// them; after that, syncing must settle.
			settled := false
			for round := 0; round < 3*len(devices)+3 && !settled; round++ {
				settled = true
				for i, d := range devices {
					if a := s.sync(t, i, d); a != None {
						settled = false
					}
				}
				for dev := range s.conflicts {
					s.resolve(dev, rng.Intn(2) == 0)
					settled = false
				}
			}
			if !settled {
				t.Fatal("devices did not settle")
			}
			if s.head == 0 {
				return
			}
			for i, d := range devices {
				if d.local != s.snaps[s.head].content {
					t.Fatalf("device %d holds %q, head is %q", i, d.local, s.snaps[s.head].content)
				}
			}
		})
	}
}
