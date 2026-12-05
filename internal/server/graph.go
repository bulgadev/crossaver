package server

// History graph layout for the panel, in the style of `git log --graph`.
//
// Snapshots arrive newest first. Parents always have smaller ids than their
// children, so that order is topological and one pass is enough. Each lane
// remembers which snapshot it is waiting to reach; a snapshot takes the
// lane that waits for it, lanes from its other children join in, and its
// merge parent (left by conflict resolution) opens a new lane below it.

const (
	laneWidth = 18
	rowHeight = 44
)

type graphNode struct {
	ID          int64
	Parent      int64 // 0 = none
	MergeParent int64 // 0 = none
}

// Seg is one line of the drawing, in pixels.
type Seg struct {
	X1, Y1, X2, Y2 int
	Lane           int
}

// GraphRow is the drawing for one snapshot row.
type GraphRow struct {
	Width int
	CX    int
	CY    int
	Lane  int
	Segs  []Seg
}

func laneX(i int) int { return i*laneWidth + laneWidth/2 }

// layoutGraph returns one row per node, in the same order. Lane 0 is kept
// for the head, so the main history stays on the left even when a newer
// conflict branch sits above it.
func layoutGraph(nodes []graphNode, headID int64) []GraphRow {
	var lanes []int64 // lanes[i] = id the lane waits for, 0 = free
	// pending is true while lane 0 is held for a head not reached yet; the
	// lane is invisible until then.
	pending := false
	if headID != 0 {
		lanes, pending = []int64{headID}, true
	}
	rows := make([]GraphRow, len(nodes))
	mid := rowHeight / 2

	alloc := func(id int64) int {
		for i, w := range lanes {
			if w == 0 {
				lanes[i] = id
				return i
			}
		}
		lanes = append(lanes, id)
		return len(lanes) - 1
	}

	for n, node := range nodes {
		row := &rows[n]

		col := -1
		var joins []int
		for i, w := range lanes {
			if w != node.ID {
				continue
			}
			if col == -1 {
				col = i
			} else {
				joins = append(joins, i)
			}
		}
		hasChild := col != -1
		if pending && node.ID == headID {
			hasChild, pending = false, false
		}
		if col == -1 {
			col = alloc(node.ID)
		}

		// Lanes passing straight through this row.
		for i, w := range lanes {
			if pending && i == 0 {
				continue
			}
			if w != 0 && w != node.ID {
				row.Segs = append(row.Segs, Seg{laneX(i), 0, laneX(i), rowHeight, i})
			}
		}
		if hasChild {
			row.Segs = append(row.Segs, Seg{laneX(col), 0, laneX(col), mid, col})
		}
		for _, j := range joins {
			row.Segs = append(row.Segs, Seg{laneX(j), 0, laneX(col), mid, j})
			lanes[j] = 0
		}

		lanes[col] = node.Parent
		if node.Parent != 0 {
			row.Segs = append(row.Segs, Seg{laneX(col), mid, laneX(col), rowHeight, col})
		}
		if node.MergeParent != 0 {
			m := -1
			for i, w := range lanes {
				if w == node.MergeParent {
					m = i
					break
				}
			}
			if m == -1 {
				m = alloc(node.MergeParent)
			}
			row.Segs = append(row.Segs, Seg{laneX(col), mid, laneX(m), rowHeight, m})
		}

		// Trim free lanes on the right so the graph doesn't grow forever.
		for len(lanes) > 0 && lanes[len(lanes)-1] == 0 {
			lanes = lanes[:len(lanes)-1]
		}

		width := len(lanes)
		for _, s := range row.Segs {
			if l := s.X1/laneWidth + 1; l > width {
				width = l
			}
			if l := s.X2/laneWidth + 1; l > width {
				width = l
			}
		}
		if col+1 > width {
			width = col + 1
		}
		row.Width = width * laneWidth
		row.CX, row.CY, row.Lane = laneX(col), mid, col
	}
	return rows
}
