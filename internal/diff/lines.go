// SPDX-License-Identifier: Apache-2.0

package diff

import "context"

// hunk is a place where two texts differ: lines a0 to a1 of the first, without
// a1, are lines b0 to b1 of the second. Lines count from 0.
type hunk struct{ a0, a1, b0, b1 int }

// compareLines finds the places where a and b differ, in order. Between two of
// them the lines are the same. It is Myers' algorithm in linear space ("An O(ND)
// Difference Algorithm and Its Variations", 1986), which finds the fewest changed
// lines, but it stops looking for the best split of a part after a while: two
// large texts with little in common get a right answer, not the shortest one.
func compareLines(ctx context.Context, a, b []string) ([]hunk, error) {
	// Numbers are faster to compare than lines.
	ids := make(map[string]int32, len(a))
	number := func(lines []string) []int32 {
		out := make([]int32, len(lines))
		for i, l := range lines {
			id, ok := ids[l]
			if !ok {
				id = int32(len(ids))
				ids[l] = id
			}
			out[i] = id
		}
		return out
	}
	na, nb := number(a), number(b)

	// A line that the other text does not have is a change for sure. Without
	// these, texts with nothing in common are done at once.
	inA, inB := make([]bool, len(ids)), make([]bool, len(ids))
	for _, id := range na {
		inA[id] = true
	}
	for _, id := range nb {
		inB[id] = true
	}
	s := &solver{ctx: ctx, goneA: make([]bool, len(na)), goneB: make([]bool, len(nb))}
	keep := func(lines []int32, other, gone []bool) (kept []int32, at []int) {
		for i, id := range lines {
			if other[id] {
				kept, at = append(kept, id), append(at, i)
			} else {
				gone[i] = true
			}
		}
		return kept, at
	}
	s.a, s.atA = keep(na, inB, s.goneA)
	s.b, s.atB = keep(nb, inA, s.goneB)
	size := len(s.a) + len(s.b) + 3
	s.fwd, s.back = make([]int, size), make([]int, size)
	if err := s.solve(0, len(s.a), 0, len(s.b)); err != nil {
		return nil, err
	}

	var out []hunk
	for i, j := 0, 0; i < len(a) || j < len(b); {
		h := hunk{i, i, j, j}
		for ; i < len(a) && s.goneA[i]; i++ {
			h.a1++
		}
		for ; j < len(b) && s.goneB[j]; j++ {
			h.b1++
		}
		if h.a0 == h.a1 && h.b0 == h.b1 {
			i, j = i+1, j+1
			continue
		}
		out = append(out, h)
	}
	return slide(out, na, nb), nil
}

// slide moves lines that were only added, or only removed, as far down as they
// can go: a new function then starts at its first line, not at the brace that
// ends the one before. Places that meet become one.
func slide(hunks []hunk, a, b []int32) []hunk {
	var out []hunk
	for i, h := range hunks {
		nextA, nextB := len(a), len(b)
		if i+1 < len(hunks) {
			nextA, nextB = hunks[i+1].a0, hunks[i+1].b0
		}
		for h.a1 < nextA && h.b1 < nextB && (h.a0 == h.a1 && b[h.b0] == b[h.b1] || h.b0 == h.b1 && a[h.a0] == a[h.a1]) {
			h = hunk{h.a0 + 1, h.a1 + 1, h.b0 + 1, h.b1 + 1}
		}
		if i+1 < len(hunks) && h.a1 == nextA && h.b1 == nextB {
			hunks[i+1].a0, hunks[i+1].b0 = h.a0, h.b0
			continue
		}
		out = append(out, h)
	}
	return out
}

// maxCost is how many changed lines solve looks through for the best split.
const maxCost = 1000

type solver struct {
	ctx          context.Context //nolint:containedctx // lives as long as one call
	a, b         []int32         // the lines that both texts have
	atA, atB     []int           // where they are in the texts
	goneA, goneB []bool          // by line of the text: not in the other one
	fwd, back    []int           // see split
}

// solve marks what differs between a[a0:a1] and b[b0:b1].
func (s *solver) solve(a0, a1, b0, b1 int) error {
	for {
		for a0 < a1 && b0 < b1 && s.a[a0] == s.b[b0] {
			a0, b0 = a0+1, b0+1
		}
		for a0 < a1 && b0 < b1 && s.a[a1-1] == s.b[b1-1] {
			a1, b1 = a1-1, b1-1
		}
		if a0 == a1 || b0 == b1 {
			for ; a0 < a1; a0++ {
				s.goneA[s.atA[a0]] = true
			}
			for ; b0 < b1; b0++ {
				s.goneB[s.atB[b0]] = true
			}
			return nil
		}
		if err := s.ctx.Err(); err != nil {
			return err
		}
		x, y := s.split(s.a[a0:a1], s.b[b0:b1])
		if err := s.solve(a0, a0+x, b0, b0+y); err != nil {
			return err
		}
		a0, b0 = a0+x, b0+y
	}
}

// never is a place that no path reaches.
const never = -1 << 40

// split returns a point on a shortest path from the start of a and b to their
// ends, neither of the two. A path goes one line of a further (removed), one of b
// (added), or one of both when they are the same. Paths from the start and from
// the end grow by one change at a time until two of them meet. fwd holds, for
// each diagonal k = x-y, the furthest x that a path from the start reaches; back
// the same from the end, with x and y counted from there.
// The first and the last lines of a and b must differ.
func (s *solver) split(a, b []int32) (x, y int) {
	n, m := len(a), len(b)
	mid := m + 1 // the index of diagonal 0: they go from -m-1 to n+1
	fwd, back := s.fwd[:n+m+3], s.back[:n+m+3]
	fwd[mid], back[mid] = 0, 0
	delta := n - m // diagonal k from the start is delta-k from the end
	for cost := 1; ; cost++ {
		low, high := -cost+2*max(0, cost-m), cost-2*max(0, cost-n)
		for _, v := range [][]int{fwd, back} {
			if cost <= m+1 {
				v[mid-cost] = never
			}
			if cost <= n+1 {
				v[mid+cost] = never
			}
			if cost+1 <= m+1 {
				v[mid-cost-1] = never
			}
			if cost+1 <= n+1 {
				v[mid+cost+1] = never
			}
		}
		for k := low; k <= high; k += 2 {
			x := step(fwd, mid+k, k, n, m)
			for x >= 0 && x < n && x-k < m && a[x] == b[x-k] {
				x++
			}
			fwd[mid+k] = x
			if o := delta - k; x >= 0 && delta&1 != 0 && -cost < o && o < cost && x+back[mid+o] >= n {
				return x, x - k
			}
		}
		for k := low; k <= high; k += 2 {
			x := step(back, mid+k, k, n, m)
			for x >= 0 && x < n && x-k < m && a[n-1-x] == b[m-1-x+k] {
				x++
			}
			back[mid+k] = x
			if o := delta - k; x >= 0 && delta&1 == 0 && -cost <= o && o <= cost && x+fwd[mid+o] >= n {
				return n - x, m - x + k
			}
		}
		if cost >= maxCost {
			best := 0
			for k := low; k <= high; k += 2 {
				if f := fwd[mid+k]; f >= 0 && 2*f-k > best {
					x, y, best = f, f-k, 2*f-k
				}
			}
			return x, y
		}
	}
}

// step is the furthest x on diagonal k with one change more than on the
// diagonals beside it, or never. i is the index of k in v.
func step(v []int, i, k, n, m int) int {
	x := never
	if right := v[i-1] + 1; right > 0 && right <= n {
		x = right
	}
	if down := v[i+1]; down >= 0 && down-k <= m {
		x = max(x, down)
	}
	return x
}
