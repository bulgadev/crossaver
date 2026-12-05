package server

import "testing"

func TestLayoutLinear(t *testing.T) {
	rows := layoutGraph([]graphNode{{ID: 3, Parent: 2}, {ID: 2, Parent: 1}, {ID: 1}}, 3)
	for i, r := range rows {
		if r.Lane != 0 {
			t.Fatalf("row %d in lane %d, want 0", i, r.Lane)
		}
	}
	if len(rows[2].Segs) != 1 { // only the line coming down from its child
		t.Fatalf("root row segs: %+v", rows[2].Segs)
	}
}

// 5 resolves a conflict: parent 3 (old head), merge parent 4 (branch whose
// parent is 2). 3's parent is 2 as well.
//
//	5
//	|\
//	| 4
//	3 |
//	|/
//	2
//	1
func TestLayoutConflictResolution(t *testing.T) {
	rows := layoutGraph([]graphNode{
		{ID: 5, Parent: 3, MergeParent: 4},
		{ID: 4, Parent: 2},
		{ID: 3, Parent: 2},
		{ID: 2, Parent: 1},
		{ID: 1},
	}, 5)
	lanes := []int{rows[0].Lane, rows[1].Lane, rows[2].Lane, rows[3].Lane, rows[4].Lane}
	want := []int{0, 1, 0, 0, 0}
	for i := range want {
		if lanes[i] != want[i] {
			t.Fatalf("lanes = %v, want %v", lanes, want)
		}
	}
	// Row for 2 must have a join from lane 1.
	joined := false
	for _, s := range rows[3].Segs {
		if s.X1 == laneX(1) && s.X2 == laneX(0) {
			joined = true
		}
	}
	if !joined {
		t.Fatalf("branch lane never joins back: %+v", rows[3].Segs)
	}
}

// An open conflict: branch 4 (parent 2) has no child yet, head is 3.
func TestLayoutOpenBranch(t *testing.T) {
	rows := layoutGraph([]graphNode{
		{ID: 4, Parent: 2},
		{ID: 3, Parent: 2},
		{ID: 2},
	}, 3)
	if rows[0].Lane != 1 || rows[1].Lane != 0 {
		t.Fatalf("branch in lane %d, head in lane %d; want 1 and 0", rows[0].Lane, rows[1].Lane)
	}
	// Nothing is drawn in lane 0 above the head.
	for _, s := range rows[0].Segs {
		if s.Lane == 0 {
			t.Fatalf("lane 0 drawn above the head: %+v", s)
		}
	}
	for _, s := range rows[1].Segs {
		if s.Lane == 0 && s.Y1 == 0 {
			t.Fatalf("head has a line from above: %+v", s)
		}
	}
}
