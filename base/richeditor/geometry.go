package richeditor

import (
	"math"
	"slices"
	"sort"

	"github.com/nsgo-dev/nsgo/core"
)

// boxOf is a block's box in the content box.
func (v *rv) boxOf(b *block) (Rect2, bool) {
	return v.refBox(b.ref)
}

func (v *rv) refBox(r *core.Ref) (Rect2, bool) {
	box, ok := r.Bounds()
	origin, have := v.content.Bounds()
	if !ok || !have {
		return Rect2{}, false
	}
	return Rect2{float64(box.Origin.X - origin.Origin.X), float64(box.Origin.Y - origin.Origin.Y), float64(box.Size.Width), float64(box.Size.Height)}, true
}

// textblockAt is the textblock holding pos, nil for none.
func (v *rv) textblockAt(pos int) *block {
	at := sort.Search(len(v.textblocks), func(i int) bool {
		b := v.textblocks[i]
		return b.pos+1+b.nowNode.Content.Size >= pos
	})
	if at < len(v.textblocks) && v.textblocks[at].pos < pos {
		return v.textblocks[at]
	}
	return nil
}

// CoordsAtPos implements Geometry.
func (v *rv) CoordsAtPos(pos int) (Rect2, bool) {
	b := v.textblockAt(pos)
	if b == nil {
		if GapCursorValid(v.s.State().Doc.Resolve(pos)) {
			if r, ok := v.gapBox(pos); ok {
				return r, true
			}
		}
		for _, l := range v.leaves {
			if l.pos == pos {
				if r, ok := v.boxOf(l); ok {
					r.Width = 0
					return r, true
				}
			}
		}
		return Rect2{}, false
	}
	frame, ok := v.boxOf(b)
	if !ok {
		return Rect2{}, false
	}
	off := pos - b.pos - 1
	text := b.textOf(off)
	// A composition's caret is after what it composed.
	if st := v.s.State(); v.composing.GetUntracked() != "" && st.Selection.Head() == pos {
		for _, r := range b.runs {
			if r.docLen == 0 && r.docAt == off {
				text = r.textAt + r.textLen
			}
		}
	}
	upstream := v.lineUpstream && pos == v.s.State().Selection.Head()
	box, ok := b.ref.TextCaretBox(text, upstream)
	if !ok {
		return Rect2{frame.X, frame.Y, 0, frame.Height}, true
	}
	return Rect2{frame.X + float64(box.Origin.X), frame.Y + float64(box.Origin.Y), 0, float64(box.Size.Height)}, true
}

func rectDistance(r Rect2, x, y float64) float64 {
	dx := max(r.X-x, 0, x-(r.X+r.Width))
	dy := max(r.Y-y, 0, y-(r.Y+r.Height))
	// Height first: a click beside a line goes to that line.
	return dy*4096 + dx
}

// cellOf is the table cell around b, nil for none.
func cellOf(b *block) *block {
	for p := b.parent; p != nil; p = p.parent {
		if isCellType(p.typ) {
			return p
		}
	}
	return nil
}

// hit is the nearest textblock to a point, a press in a cell staying in that
// cell, since a neighbor beside it may be nearer.
func (v *rv) hit(x, y float64) *block {
	var inCell *block
	for _, t := range v.tables {
		for _, c := range t.kids.GetUntracked() {
			if r, ok := v.boxOf(c); ok && x >= r.X && x < r.X+r.Width && y >= r.Y && y < r.Y+r.Height {
				inCell = c
			}
		}
	}
	best, bestAt := math.Inf(1), (*block)(nil)
	for _, b := range v.textblocks {
		if inCell != nil && cellOf(b) != inCell {
			continue
		}
		if r, ok := v.boxOf(b); ok {
			if d := rectDistance(r, x, y); d < best {
				best, bestAt = d, b
			}
		}
	}
	return bestAt
}

// PosAtCoords implements Geometry.
func (v *rv) PosAtCoords(x, y float64) (int, bool) {
	b := v.hit(x, y)
	if b == nil {
		return 0, false
	}
	frame, _ := v.boxOf(b)
	t, _, ok := b.ref.TextCaretAt(core.Point{X: core.Points(x - frame.X), Y: core.Points(y - frame.Y)})
	if !ok {
		return b.pos + 1, true
	}
	return b.pos + 1 + b.docOf(t), true
}

// blockInDirection reports whether frame lies beyond bounds in direction dir,
// with a small tolerance for zero-gap layouts and subpixel rounding.
func blockInDirection(frame, bounds Rect2, dir int) bool {
	const eps = 0.5
	if dir < 0 {
		return frame.Y+frame.Height <= bounds.Y+eps && frame.Y < bounds.Y
	}
	return frame.Y >= bounds.Y+bounds.Height-eps && frame.Y+frame.Height > bounds.Y+bounds.Height
}

func isAncestorBlock(anc, b *block) bool {
	for p := b; p != nil; p = p.parent {
		if p == anc {
			return true
		}
	}
	return false
}

// sameTableColumn reports whether cell b lies beyond a in direction dir within
// their shared table and shares at least one column with a.
func (v *rv) sameTableColumn(a, b *block, dir int) bool {
	ra, rb := a.rect.GetUntracked(), b.rect.GetUntracked()
	if ra.Right > ra.Left && rb.Right > rb.Left {
		if ra.Left >= rb.Right || rb.Left >= ra.Right {
			return false
		}
		if dir < 0 {
			return rb.Bottom <= ra.Top
		}
		return rb.Top >= ra.Bottom
	}
	ba, okA := v.boxOf(a)
	bb, okB := v.boxOf(b)
	if !okA || !okB {
		return true
	}
	const eps = 0.5
	if min(ba.X+ba.Width, bb.X+bb.Width) <= max(ba.X, bb.X)+eps {
		return false
	}
	if dir < 0 {
		return bb.Y+bb.Height <= ba.Y+eps
	}
	return bb.Y >= ba.Y+ba.Height-eps
}

// adjacentBlock finds the nearest textblock to current in direction dir.
// When current is inside a table cell, blocks in the same cell are tried first,
// and leaving the cell stays within the cell's column(s) of that table.
func (v *rv) adjacentBlock(current *block, bounds Rect2, x float64, dir int) (*block, Rect2) {
	var curCell *block
	if current != nil {
		curCell = cellOf(current)
	}
	edgeOf := func(r Rect2) float64 {
		if dir > 0 {
			return r.Y + r.Height
		}
		return r.Y
	}
	if curCell != nil {
		edge := edgeOf(bounds)
		best := math.Inf(1)
		var target *block
		var box Rect2
		for _, b := range v.textblocks {
			if b == current || cellOf(b) != curCell {
				continue
			}
			frame, found := v.boxOf(b)
			if !found || !blockInDirection(frame, bounds, dir) {
				continue
			}
			if distance := rectDistance(frame, x, edge); distance < best {
				best, target, box = distance, b, frame
			}
		}
		if target != nil {
			return target, box
		}
	}
	exitBounds := bounds
	if curCell != nil {
		if cellBox, ok := v.boxOf(curCell); ok {
			exitBounds = cellBox
		}
	}
	edge := edgeOf(exitBounds)
	bestCell, bestBlock := math.Inf(1), math.Inf(1)
	bestInX := false
	var target *block
	var box Rect2
	for _, b := range v.textblocks {
		if b == current {
			continue
		}
		bCell := cellOf(b)
		if curCell != nil && bCell == curCell {
			continue
		}
		if curCell != nil && bCell != nil && curCell.parent == bCell.parent && !v.sameTableColumn(curCell, bCell, dir) {
			continue
		}
		frame, found := v.boxOf(b)
		if !found || !blockInDirection(frame, exitBounds, dir) {
			continue
		}
		blockDist := rectDistance(frame, x, edge)
		cellDist := blockDist
		primary := frame
		if bCell != nil && !isAncestorBlock(bCell, current) {
			if cellBox, ok := v.boxOf(bCell); ok {
				cellDist = rectDistance(cellBox, x, edge)
				primary = cellBox
			}
		}
		inX := x >= primary.X && x < primary.X+primary.Width
		better := cellDist < bestCell ||
			(cellDist == bestCell && inX && !bestInX) ||
			(cellDist == bestCell && inX == bestInX && blockDist < bestBlock)
		if better {
			bestCell, bestInX, bestBlock, target, box = cellDist, inX, blockDist, b, frame
		}
	}
	return target, box
}

// adjacentLine tries the neighboring line in the current textblock before
// crossing to a block in that direction. A point just outside a block can
// still be nearer that block than the next one when the editor has a gap.
func (v *rv) adjacentLine(current *block, caret Rect2, x float64, dir int) (int, bool, bool) {
	edge := caret.Y
	if dir > 0 {
		edge += caret.Height
	}
	bounds := caret
	if current != nil {
		if frame, ok := v.boxOf(current); ok {
			bounds = frame
			y := edge + float64(dir) - frame.Y
			offset, up, found := current.ref.TextCaretAt(core.Point{X: core.Points(x - frame.X), Y: core.Points(y)})
			if found {
				next, found := current.ref.TextCaretBox(offset, up)
				if found && float64(dir)*(frame.Y+float64(next.Origin.Y)-caret.Y) > 0.5 {
					return current.pos + 1 + current.docOf(offset), up, true
				}
			}
		}
	}
	target, box := v.adjacentBlock(current, bounds, x, dir)
	if target == nil {
		return 0, false, false
	}
	y := box.Height
	if dir > 0 {
		y = 0
	}
	offset, upstream, _ := target.ref.TextCaretAt(core.Point{X: core.Points(x - box.X), Y: core.Points(y)})
	return target.pos + 1 + target.docOf(offset), upstream, true
}

// leafAt is the atom block at a point.
func (v *rv) leafAt(x, y float64) *block {
	for _, l := range v.leaves {
		if r, ok := v.boxOf(l); ok && x >= r.X && x < r.X+r.Width && y >= r.Y && y < r.Y+r.Height {
			return l
		}
	}
	return nil
}

func (v *rv) selectionRects() []Rect2 {
	sel := v.s.State().Selection
	switch sel.(type) {
	case *CellSelection, *NodeSelection:
		return nil
	}
	if sel.Empty() {
		return nil
	}
	return v.rangeRects(sel.From(), sel.To())
}

// rangeRects returns the visual line boxes of the document range from..to in content coordinates.
func (v *rv) rangeRects(from, to int) []Rect2 {
	if from >= to {
		return nil
	}
	var out []Rect2
	for _, b := range v.textblocks {
		start, end := b.pos+1, b.pos+1+b.nowNode.Content.Size
		if end < from {
			continue
		}
		if start > to {
			break
		}
		frame, ok := v.boxOf(b)
		if !ok {
			continue
		}
		a, z := b.textOf(max(from, start)-start), b.textOf(min(to, end)-start)
		boxes := b.ref.TextRangeBoxes(a, z)
		for _, box := range boxes {
			out = append(out, Rect2{frame.X + float64(box.Origin.X), frame.Y + float64(box.Origin.Y), float64(box.Size.Width), float64(box.Size.Height)})
		}
		// A selected line break shows as a sliver.
		if len(boxes) == 0 || to > end {
			if c, ok := b.ref.TextCaretBox(z, false); ok {
				out = append(out, Rect2{frame.X + float64(c.Origin.X), frame.Y + float64(c.Origin.Y), 4, float64(c.Size.Height)})
			}
		}
	}
	return out
}

// SelectionRect implements Geometry: the union of the selection's lines, or
// of its cells, or the node it holds.
func (v *rv) SelectionRect() (Rect2, bool) {
	var boxes []Rect2
	switch s := v.s.State().Selection.(type) {
	case *CellSelection:
		table := s.AnchorCell.Node(-1)
		start := s.AnchorCell.Start(-1)
		m := TableMapOf(table)
		cells := m.CellsInRect(m.RectBetween(s.AnchorCell.Pos-start, s.HeadCell.Pos-start))
		for _, t := range v.tables {
			if t.nowNode != table {
				continue
			}
			for _, k := range t.kids.GetUntracked() {
				if slices.Contains(cells, k.pos-start) {
					if r, ok := v.boxOf(k); ok {
						boxes = append(boxes, r)
					}
				}
			}
		}
	case *NodeSelection:
		for _, l := range v.leaves {
			if l.pos == s.From() {
				if r, ok := v.boxOf(l); ok {
					boxes = append(boxes, r)
				}
			}
		}
		if len(boxes) == 0 {
			// An inline node's selection reaches across the atom.
			if a, ok := v.CoordsAtPos(s.From()); ok {
				z, have := v.CoordsAtPos(s.To())
				if !have || z.Y != a.Y {
					z = a
				}
				boxes = append(boxes, Rect2{a.X, min(a.Y, z.Y), z.X + z.Width - a.X, max(a.Height, z.Y+z.Height-a.Y)})
			}
		}
	default:
		boxes = v.selectionRects()
		if len(boxes) == 0 {
			if r, ok := v.CoordsAtPos(s.Head()); ok {
				boxes = []Rect2{r}
			}
		}
	}
	if len(boxes) == 0 {
		return Rect2{}, false
	}
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, b := range boxes {
		x0, y0, x1, y1 = min(x0, b.X), min(y0, b.Y), max(x1, b.X+b.Width), max(y1, b.Y+b.Height)
	}
	return Rect2{x0, y0, x1 - x0, y1 - y0}, true
}

// revealCaret scrolls the head into view after a change that asks to.
func (v *rv) revealCaret() {
	if !v.reveal {
		return
	}
	r, ok := v.CoordsAtPos(v.s.State().Selection.Head())
	if !ok {
		return
	}
	v.reveal = false
	height := float64(v.viewport.GetUntracked().Height)
	y := float64(v.scrollY.GetUntracked())
	const margin = 4
	switch {
	case height <= 0:
	case r.Y-margin < y:
		v.vs.ScrollTo(core.Point{Y: core.Points(max(r.Y-margin, 0))}, false)
	case r.Y+r.Height+margin > y+height:
		v.vs.ScrollTo(core.Point{Y: core.Points(r.Y + r.Height + margin - height)}, false)
	}
}

// eachBlock calls f on every block under b in document order, until f
// returns false.
func eachBlock(b *block, f func(*block) bool) bool {
	for _, k := range b.kids.GetUntracked() {
		if !f(k) || !eachBlock(k, f) {
			return false
		}
	}
	return true
}

// gapBox is a gap's place: the top of the block after it, else the bottom
// of the one before.
func (v *rv) gapBox(pos int) (Rect2, bool) {
	var after, before *block
	eachBlock(v.root, func(b *block) bool {
		if b.pos == pos && after == nil {
			after = b
		}
		if b.pos+b.nowNode.NodeSize() == pos {
			before = b
		}
		return b.pos <= pos
	})
	if after != nil {
		if r, ok := v.boxOf(after); ok {
			return Rect2{r.X, r.Y, 0, 0}, true
		}
	}
	if before != nil {
		if r, ok := v.boxOf(before); ok {
			return Rect2{r.X, r.Y + r.Height, 0, 0}, true
		}
	}
	return Rect2{}, false
}

// gapAt is the gap a point is in: above, between or below the blocks of
// the container it falls in, where a gap cursor may stand.
func (v *rv) gapAt(x, y float64) (int, bool) { return v.gapIn(v.root, x, y) }

func (v *rv) gapIn(b *block, x, y float64) (int, bool) {
	kids := b.kids.GetUntracked()
	valid := func(pos int) (int, bool) { return pos, GapCursorValid(v.s.State().Doc.Resolve(pos)) }
	if tableRole(b.typ) == "table" {
		for _, c := range kids {
			if r, ok := v.boxOf(c); ok && x >= r.X && x < r.X+r.Width && y >= r.Y && y < r.Y+r.Height {
				return v.gapIn(c, x, y)
			}
		}
		return 0, false
	}
	for _, k := range kids {
		r, ok := v.boxOf(k)
		if !ok {
			continue
		}
		if y < r.Y {
			return valid(k.pos)
		}
		if y < r.Y+r.Height {
			if k.typ.IsTextblock() || k.typ.IsAtom() {
				return 0, false
			}
			return v.gapIn(k, x, y)
		}
	}
	if n := len(kids); n > 0 {
		last := kids[n-1]
		return valid(last.pos + last.nowNode.NodeSize())
	}
	return 0, false
}
