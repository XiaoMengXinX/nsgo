// Package textselect is what the Windows and Linux backends share of a
// selection across the texts of an area (driver.SelectionModel): the
// texts as the model reads them, hit-tested through their layouts. macOS,
// whose texts AppKit places, shares its Plane and ScrollTree.
package textselect

import (
	"slices"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/icu"
)

// Text is one text of an area: its node, its content as ItemText gave it,
// its content box where the layout puts it in the window, its layout, and
// the plane it is drawn in, nil where its box is.
type Text struct {
	ID        driver.NodeID
	Content   string
	Spans     []driver.TextSpan
	Box       driver.Bounds
	Layout    driver.TextHitTester
	Continues bool
	Plane     *Plane
}

// Selection is the selection of one area: the model over the area's
// texts, listed again before each use, and whether the pointer that
// started it is still down.
type Selection struct {
	Area     driver.NodeID
	Texts    []Text
	Model    driver.SelectionModel
	Dragging bool
	// OnPress says the press that started the selection is on a press
	// target, a text's link or a pressable view: the press goes on to it
	// until the drag passes PressSlop, as on macOS.
	OnPress   bool
	pressedAt driver.Point
	Told      driver.Bounds
	ToldText  string
	// ToldRanges are the per-text ranges the area last reported: a
	// selection whose text and extent stay, such as the same words on
	// another text, still reports anew.
	ToldRanges []driver.SelectedRange
	toldFocus  driver.SelectedCaret
}

// PressSlop is how far a press on a press target may move, in points,
// and still press it rather than select.
const PressSlop = 10

// Press starts the selection's drag at p, a point of the window, on a
// press target if onPress.
// When the press itself selects text (a double or triple click, or a
// Shift-click extending a selection), the selection takes the press rather
// than the target.
func (s *Selection) Press(p driver.Point, clicks int, extend, onPress bool) {
	s.Model.Press(s, s.at(p), clicks, extend)
	s.Dragging, s.OnPress, s.pressedAt = true, onPress && s.Model.IsEmpty(), p
}

// Drag reports whether a drag to p, a point of the window, selects. A drag from a press target
// selects once it passes PressSlop; endsPress reports that moment, when
// the target's press is no press.
func (s *Selection) Drag(p driver.Point) (selects, endsPress bool) {
	if !s.Dragging {
		return false, false
	}
	if s.OnPress {
		dx, dy := float64(p.X-s.pressedAt.X), float64(p.Y-s.pressedAt.Y)
		if dx*dx+dy*dy <= PressSlop*PressSlop {
			return false, false
		}
		s.OnPress, endsPress = false, true
	}
	s.Follow(p)
	return true, endsPress
}

// Release ends the selection's drag and reports whether it took the
// release: a press on a press target that never dragged goes on to it.
func (s *Selection) Release() bool {
	took := s.Dragging && !s.OnPress
	s.Dragging, s.OnPress = false, false
	return took
}

// LinkText reports whether a text with spans takes presses for its
// links, which still let a press select.
func LinkText(spans []driver.TextSpan) bool {
	for i := range spans {
		if spans[i].LinkOnly() && !spans[i].Hidden {
			return true
		}
	}
	return false
}

// Tell returns the event reporting the selection's text, per-text ranges and extent to its area, the extent at origin in the coordinates of its texts' boxes; false when none changed, as the extent stays while the selection moves within one text. A cleared selection reports none.
func (s *Selection) Tell(origin driver.Point, cleared bool) (driver.Event, bool) {
	var b driver.Bounds
	text := ""
	var ranges []driver.SelectedRange
	var focus driver.SelectedCaret
	if !cleared {
		b = s.Model.Extent(s)
		text = s.Model.Text(s)
		ranges = s.Selected()
		focus = s.Model.Focus(s)
	}
	if b.Size.Height > 0 {
		b.Origin.X -= origin.X
		b.Origin.Y -= origin.Y
	}
	if b == s.Told && text == s.ToldText && focus == s.toldFocus && slices.Equal(ranges, s.ToldRanges) {
		return driver.Event{}, false
	}
	s.Told, s.ToldText, s.ToldRanges, s.toldFocus = b, text, ranges, focus
	return driver.Event{Kind: driver.EventSelectionChange, ID: s.Area, Point: b.Origin, Size: b.Size, Text: text, Ranges: ranges, SelectionFocus: focus}, true
}

// Len implements driver.SelectionTexts.
func (s *Selection) Len() int { return len(s.Texts) }

// Content implements driver.SelectionTexts.
func (s *Selection) Content(i int) string { return s.Texts[i].Content }

// Spans implements driver.SelectionSpans.
func (s *Selection) Spans(i int) []driver.TextSpan { return s.Texts[i].Spans }

// Continues implements driver.SelectionContinuations.
func (s *Selection) Continues(i int) bool { return s.Texts[i].Continues }

// Frame implements driver.SelectionTexts.
func (s *Selection) Frame(i int) driver.Bounds { return s.Texts[i].Box }

// Key implements driver.SelectionTexts.
func (s *Selection) Key(i int) uint64 { return uint64(s.Texts[i].ID) }

// OffsetAt implements driver.SelectionTexts.
func (s *Selection) OffsetAt(i int, p driver.Point) int {
	t := s.Texts[i]
	return t.Layout.HitTest(driver.Point{X: p.X - t.Box.Origin.X, Y: p.Y - t.Box.Origin.Y}).Offset
}

// WordRange implements driver.WordBreaker with ICU.
func (*Selection) WordRange(text string, offset int) (int, int) {
	return icu.WordRange(text, offset)
}

// NextWord implements driver.WordBreaker with ICU.
func (*Selection) NextWord(text string, offset int, dir int) int {
	return icu.NextWord(text, offset, dir)
}

// RangeRects implements driver.SelectionCharacters.
func (s *Selection) RangeRects(i, start, end int, out []driver.Bounds) []driver.Bounds {
	return s.Texts[i].Layout.RangeRects(start, end, out)
}

// Ranges returns what each text, by its ID, has selected.
func (s *Selection) Ranges() map[driver.NodeID]driver.SelectionRange {
	ranges := s.Model.Ranges(s)
	out := make(map[driver.NodeID]driver.SelectionRange, len(ranges))
	for _, r := range ranges {
		out[s.Texts[r.Text].ID] = r
	}
	return out
}

// Selected returns what each text has selected, by its node, in document order: what EventSelectionChange's Ranges carries.
func (s *Selection) Selected() []driver.SelectedRange {
	model := s.Model.Ranges(s)
	out := make([]driver.SelectedRange, len(model))
	for i, r := range model {
		out[i] = driver.SelectedRange{ID: s.Texts[r.Text].ID, Start: r.Start, End: r.End}
	}
	return out
}

// Taker is what a view under a press is to a selection.
type Taker uint8

const (
	// Passes lets the press go on to the views around.
	Passes Taker = iota
	// Keeps takes the press itself: a field, a page or a view that
	// follows pans. A pressable view passes: a press on it still selects
	// once it drags, as on macOS.
	Keeps
	// Area is a selection area: a view with SelectionArea.
	Area
	// SelectableText is a text with SelectableOn outside any area.
	SelectableText
)

// AreaAt returns the selection area a press goes to among the views under
// it, innermost first, as Taker classifies them: the outermost area
// around the view hit, or the selectable text hit, unless a view inside
// keeps the press. ok is false when none takes it.
func AreaAt[V any](under []V, taker func(V) Taker) (area V, ok bool) {
	var text V
	hasText := false
	taken := false
	for _, v := range under {
		switch taker(v) {
		case Keeps:
			if !ok {
				taken = true
				hasText = false
			}
		case Area:
			if ok || !taken {
				area, ok = v, true
			}
		case SelectableText:
			if !taken && !ok && !hasText {
				text, hasText = v, true
			}
		}
	}
	if ok {
		return area, true
	}
	if hasText {
		return text, true
	}
	return area, false
}
