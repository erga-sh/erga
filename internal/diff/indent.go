package diff

import "cmp"

// preferredEnd compares the two boundaries of each equivalent placement.
// Git considers at most 100 positions back from the lowest placement and
// breaks ties in favor of that lower placement.
func preferredEnd(lines []string, r run, earliestEnd int) int {
	size := r.end - r.start
	first := max(earliestEnd, r.end-size-1, r.end-100)
	bestEnd, best := first, groupScore(lines, first, size)
	for end := first + 1; end <= r.end; end++ {
		score := groupScore(lines, end, size)
		if score.penalty-best.penalty+60*cmp.Compare(score.indent, best.indent) <= 0 {
			bestEnd, best = end, score
		}
	}
	return bestEnd
}

type splitScore struct {
	indent, penalty int
}

func groupScore(lines []string, end, size int) splitScore {
	start, finish := boundaryScore(lines, end-size), boundaryScore(lines, end)
	return splitScore{start.indent + finish.indent, start.penalty + finish.penalty}
}

// boundaryScore uses Git's weights for indentation changes, nearby blank
// lines, and file boundaries. Lower penalties favor a split.
func boundaryScore(lines []string, at int) splitScore {
	before, preBlank := adjacentIndent(lines, at-1, -1)
	after, postBlank := adjacentIndent(lines, at+1, 1)
	indent := -1
	if at < len(lines) {
		indent = lineIndent(lines[at])
	}
	if indent < 0 {
		indent = after
		postBlank++
	} else {
		postBlank = 0
	}
	blanks := preBlank + postBlank
	penalty := -30*blanks + 6*postBlank
	if at == 0 {
		penalty++
	}
	if at == len(lines) {
		penalty += 21
	}
	if indent >= 0 && before >= 0 {
		switch {
		case indent > before:
			penalty += -4
			if blanks > 0 {
				penalty += 14
			}
		case indent < before:
			switch {
			case blanks > 0:
				penalty += 17
			case indent < after:
				penalty += 24
			default:
				penalty += 23
			}
		}
	}
	return splitScore{indent, penalty}
}

func adjacentIndent(lines []string, at, step int) (indent, blanks int) {
	for ; at >= 0 && at < len(lines); at += step {
		if indent = lineIndent(lines[at]); indent >= 0 {
			return indent, blanks
		}
		blanks++
		if blanks == 20 {
			return 0, blanks
		}
	}
	return -1, blanks
}

func lineIndent(line string) int {
	indent := 0
	for i := range len(line) {
		switch line[i] {
		case '\t':
			indent += 8 - indent%8
		case ' ':
			indent++
		case '\r', '\n':
			// Git skips line endings without adding indentation.
		default:
			return indent
		}
		if indent >= 200 {
			return 200
		}
	}
	return -1
}
