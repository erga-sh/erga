package diff

// Count insertions and deletions separately. The fixed number of Myers
// frontiers bounds work to a constant multiple of the input size.
const sparseEditLimit = 64

type sparseStep struct {
	x       int  // furthest old line reached on this diagonal
	insert  bool // the edit entering this diagonal was an insertion
	reached bool
}

// matchSparse tries Myers with a fixed edit budget. Each frontier holds the
// furthest position on each diagonal for a given edit count. Keep the trace
// to mark edits only after a complete path has been found.
func matchSparse(a, b *side) bool {
	n, m := len(a.lines), len(b.lines)
	if n-m > sparseEditLimit || m-n > sparseEditLimit {
		return false
	}
	var trace [sparseEditLimit + 1][sparseEditLimit + 1]sparseStep
	for edits := 0; edits <= sparseEditLimit; edits++ {
		for i := 0; i <= edits; i++ {
			diagonal := 2*i - edits
			step := sparseStep{reached: edits == 0}
			if edits > 0 {
				prev := &trace[edits-1]
				if i < edits && prev[i].reached && prev[i].x-diagonal-1 < m {
					step = sparseStep{x: prev[i].x, insert: true, reached: true}
				}
				if i > 0 && prev[i-1].reached && prev[i-1].x < n &&
					(!step.reached || prev[i-1].x+1 > step.x) {
					step = sparseStep{x: prev[i-1].x + 1, reached: true}
				}
			}
			if !step.reached {
				continue
			}
			y := step.x - diagonal
			for step.x < n && y < m && a.lines[step.x] == b.lines[y] {
				step.x++
				y++
			}
			trace[edits][i] = step
			if step.x == n && y == m {
				markSparseEdits(a, b, &trace, edits, i)
				return true
			}
		}
	}
	return false
}

func markSparseEdits(a, b *side, trace *[sparseEditLimit + 1][sparseEditLimit + 1]sparseStep, edits, i int) {
	for edits > 0 {
		if trace[edits][i].insert {
			// Insertion entered this diagonal from the same frontier index.
			x := trace[edits-1][i].x
			y := x - (2*i - (edits - 1))
			b.changed[y] = true
		} else {
			i--
			a.changed[trace[edits-1][i].x] = true
		}
		edits--
	}
}
