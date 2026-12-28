package windows

import (
	"math"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

const (
	// grownMinUnits is the minimum UTF-16 length of a text eligible for
	// growing-text paragraph typesetting reuse (matching NSH's grown.rs).
	grownMinUnits = 1024
	// grownRecentLimit is the maximum number of recent long texts kept.
	grownRecentLimit = 4
	// grownChunkParagraphs and grownChunkUnits bound how many consecutive
	// paragraphs are merged into a single piece on growth or width changes.
	grownChunkParagraphs = 256
	grownChunkUnits      = 16 * 1024
	// grownMeasureCacheCap bounds cached measure widths per piece.
	grownMeasureCacheCap = 4
	// grownIdleTTL expires idle entries from the recent growing-text cache.
	grownIdleTTL = 30 * time.Second
)

// grownPieceMeasure holds a finished piece's measured height (excluding the
// empty trailing line after its final paragraph break) and horizontal extent.
type grownPieceMeasure struct {
	height float32
	left   float32
	right  float32
}

type grownMeasureKey struct {
	width uint32
	auto  bool
}

func makeGrownMeasureKey(maxWidth driver.Points) grownMeasureKey {
	if maxWidth.IsAuto() {
		return grownMeasureKey{auto: true}
	}
	return grownMeasureKey{width: math.Float32bits(max(float32(maxWidth), 0))}
}

type grownCachedMeasure struct {
	key grownMeasureKey
	val grownPieceMeasure
}

// grownOps adapts a concrete text engine (DirectWrite on Windows, or a test
// fake on any host) to grownCache.
type grownOps[P any, L any] struct {
	prepare        func(t *driver.AttributedText) P
	releasePrep    func(P)
	hasNativeState func(P) bool
	measurePiece   func(p P, maxWidth driver.Points) (grownPieceMeasure, bool)
	layoutPiece    func(p P, width driver.Points) (L, float32, bool)
	retainLayout   func(L)
	releaseLayout  func(L)
	fontGen        func() uint64
	now            func() time.Time
}

// grownPiece holds one or more finished paragraphs of a growing text prepared
// and cached independently. Reference-counted under grownCache.mu so pieces
// shared between consecutive text versions stay alive until all entries drop.
type grownPiece[P any, L any] struct {
	refs       int
	startByte  int
	endByte    int
	startUTF16 int
	endUTF16   int
	paragraphs int
	prepared   P
	measured   []grownCachedMeasure
	hasLaid    bool
	laidWidth  uint32
	laidHeight float32
	laid       L
}

func (p *grownPiece[P, L]) measuredAt(k grownMeasureKey) (grownPieceMeasure, bool) {
	for _, m := range p.measured {
		if m.key == k {
			return m.val, true
		}
	}
	return grownPieceMeasure{}, false
}

func (p *grownPiece[P, L]) recordMeasure(k grownMeasureKey, v grownPieceMeasure) {
	for i := range p.measured {
		if p.measured[i].key == k {
			p.measured[i].val = v
			return
		}
	}
	if len(p.measured) >= grownMeasureCacheCap {
		copy(p.measured[1:], p.measured[:grownMeasureCacheCap-1])
		p.measured[0] = grownCachedMeasure{key: k, val: v}
		return
	}
	p.measured = append([]grownCachedMeasure{{key: k, val: v}}, p.measured...)
}

// grownEntry is one remembered long text and its prepared finished-paragraph
// pieces. Reference-counted under grownCache.mu so an active grownPrepared
// keeps its pieces alive even if evicted from the recent list.
type grownEntry[P any, L any] struct {
	refs       int
	text       driver.AttributedText
	generation uint64
	utf16Len   int
	settled    int // byte offset after last finished paragraph, or len(text)
	pieces     []*grownPiece[P, L]
	touched    time.Time
}

// grownLaidPiece is one piece's laid-out result ready to be composed into a
// combined layout.
type grownLaidPiece[L any] struct {
	layout     L
	startByte  int
	endByte    int
	startUTF16 int
	endUTF16   int
	yOffset    float32
	height     float32
}

// grownPrepared represents a text that grew from a cached entry: finished
// paragraphs live in entry.pieces and only tail is freshly prepared.
type grownPrepared[P any, L any] struct {
	cache          *grownCache[P, L]
	entry          *grownEntry[P, L]
	tail           P
	tailStartByte  int
	tailStartUTF16 int
	released       bool
}

// grownCache caches up to grownRecentLimit recent long texts so a growing text
// (streamed code block, log, reply) reuses its finished paragraphs' typesetting.
type grownCache[P any, L any] struct {
	mu     sync.Mutex
	ops    grownOps[P, L]
	recent []*grownEntry[P, L]
}

func newGrownCache[P any, L any](ops grownOps[P, L]) *grownCache[P, L] {
	return &grownCache[P, L]{ops: ops}
}

func (c *grownCache[P, L]) retainPieceLocked(p *grownPiece[P, L]) *grownPiece[P, L] {
	p.refs++
	return p
}

func (c *grownCache[P, L]) releasePieceLocked(p *grownPiece[P, L]) {
	p.refs--
	if p.refs > 0 {
		return
	}
	if c.ops.releasePrep != nil {
		c.ops.releasePrep(p.prepared)
	}
	if p.hasLaid && c.ops.releaseLayout != nil {
		c.ops.releaseLayout(p.laid)
		p.hasLaid = false
	}
}

func (c *grownCache[P, L]) retainEntryLocked(e *grownEntry[P, L]) *grownEntry[P, L] {
	e.refs++
	return e
}

func (c *grownCache[P, L]) releaseEntryLocked(e *grownEntry[P, L]) {
	e.refs--
	if e.refs > 0 {
		return
	}
	for _, p := range e.pieces {
		c.releasePieceLocked(p)
	}
	e.pieces = nil
}

func (c *grownCache[P, L]) nowLocked() time.Time {
	if c.ops.now != nil {
		return c.ops.now()
	}
	return time.Now()
}

func (c *grownCache[P, L]) fontGenLocked() uint64 {
	if c.ops.fontGen != nil {
		return c.ops.fontGen()
	}
	return 0
}

// sweep drops entries idle for longer than grownIdleTTL.
func (c *grownCache[P, L]) sweep(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sweepLocked(now)
}

func (c *grownCache[P, L]) sweepLocked(now time.Time) {
	if len(c.recent) == 0 {
		return
	}
	kept := c.recent[:0]
	for _, e := range c.recent {
		if now.Sub(e.touched) > grownIdleTTL {
			c.releaseEntryLocked(e)
			continue
		}
		kept = append(kept, e)
	}
	clear(c.recent[len(kept):])
	c.recent = kept
}

// clear releases all cached recent entries.
func (c *grownCache[P, L]) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.recent {
		c.releaseEntryLocked(e)
	}
	clear(c.recent)
	c.recent = c.recent[:0]
}

// recentLen reports how many recent entries are currently cached (for tests).
func (c *grownCache[P, L]) recentLen() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.recent)
}

// utf16LenOf returns the UTF-16 code unit count of s.
func utf16LenOf(s string) int {
	n := 0
	for i := 0; i < len(s); {
		if b := s[i]; b < utf8.RuneSelf {
			n++
			i++
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
		i += w
	}
	return n
}

// isParagraphCut reports whether text can be split into independent paragraph
// pieces immediately before bytePos (0 < bytePos < len(text)).
//
// Cuts are allowed only after LF, CRLF (i.e. after the LF), U+2029, or a CR
// not followed by LF (and never at EOF where an LF could still arrive).
// U+2028, VT and FF do not reset paragraph shaping/indentation. When indented
// (Style.Indent > 0), a cut is disallowed where a span ends because an
// indent-only first line takes its box metrics from the span preceding it.
func isParagraphCut(text string, spans []driver.TextSpan, indented bool, bytePos int) bool {
	if bytePos <= 0 || bytePos >= len(text) {
		return false
	}
	isSep := false
	switch text[bytePos-1] {
	case '\n':
		isSep = true
	case '\r':
		isSep = text[bytePos] != '\n'
	default:
		// U+2029 PARAGRAPH SEPARATOR is UTF-8 0xE2 0x80 0xA9.
		if bytePos >= 3 && text[bytePos-3] == 0xE2 && text[bytePos-2] == 0x80 && text[bytePos-1] == 0xA9 {
			isSep = true
		}
	}
	if !isSep {
		return false
	}
	if indented {
		for _, sp := range spans {
			if sp.End == bytePos {
				return false
			}
			if sp.Start > bytePos {
				break
			}
		}
	}
	return true
}

// lastParagraphCut returns the last valid cut byte offset in text, or
// len(text) when no paragraph break exists.
func lastParagraphCut(text string, spans []driver.TextSpan, indented bool) int {
	for i := len(text) - 1; i >= 1; i-- {
		if isParagraphCut(text, spans, indented, i) {
			return i
		}
	}
	return len(text)
}

// grownEligible reports whether t may participate in growing-text reuse.
func grownEligible(t *driver.AttributedText) (int, bool) {
	if len(t.Text) < grownMinUnits || t.MaxLines > 0 {
		return 0, false
	}
	// Attachments with non-baseline alignment or non-zero descent depend on
	// per-run metrics; keep baseline-shifted attachments whole as NSH does.
	for _, a := range t.Attachments {
		if a.Align != driver.VerticalAlignBaseline || a.Descent != 0 {
			return 0, false
		}
	}
	u16 := utf16LenOf(t.Text)
	if u16 < grownMinUnits {
		return 0, false
	}
	return u16, true
}

// grownSetsLike reports whether a and b have identical whole-text paragraph
// settings and font generation so their shared prefix typesets identically.
func grownSetsLike(a, b *driver.AttributedText, aGen, bGen uint64) bool {
	return aGen == bGen &&
		a.Style.Equal(b.Style) &&
		a.MaxLines == b.MaxLines &&
		a.Ellipsize == b.Ellipsize &&
		a.Shadow == b.Shadow
}

// grownAgreementBytes returns the largest UTF-8 byte offset at which old and
// cur agree in text bytes, spans and attachments.
func grownAgreementBytes(old, cur *driver.AttributedText) int {
	n := min(len(old.Text), len(cur.Text))
	at := 0
	for at < n && old.Text[at] == cur.Text[at] {
		at++
	}
	// Step back to a UTF-8 rune boundary if we stopped mid-rune.
	for at > 0 && at < len(old.Text) && !utf8.RuneStart(old.Text[at]) {
		at--
	}
	// Clamp by first differing span.
	spMin := min(len(old.Spans), len(cur.Spans))
	for i := range spMin {
		a, b := old.Spans[i], cur.Spans[i]
		if !a.Equal(b) {
			if a.Start == b.Start && a.Style.Equal(b.Style) &&
				a.Cursor == b.Cursor && a.Link == b.Link && a.TextPress == b.TextPress && a.ContextMenu == b.ContextMenu &&
				a.Hidden == b.Hidden && a.Padded == b.Padded && a.Background == b.Background &&
				a.Copy == b.Copy && driver.ClipboardItemEqual(a.CopyItem, b.CopyItem) {
				at = min(at, min(a.End, b.End))
			} else {
				at = min(at, min(a.Start, b.Start))
			}
			spMin = -1
			break
		}
	}
	if spMin >= 0 && len(old.Spans) != len(cur.Spans) {
		if len(old.Spans) > spMin {
			at = min(at, old.Spans[spMin].Start)
		} else {
			at = min(at, cur.Spans[spMin].Start)
		}
	}
	// Clamp by first differing attachment.
	attMin := min(len(old.Attachments), len(cur.Attachments))
	for i := range attMin {
		if old.Attachments[i] != cur.Attachments[i] {
			at = min(at, min(old.Attachments[i].Offset, cur.Attachments[i].Offset))
			attMin = -1
			break
		}
	}
	if attMin >= 0 && len(old.Attachments) != len(cur.Attachments) {
		if len(old.Attachments) > attMin {
			at = min(at, old.Attachments[attMin].Offset)
		} else {
			at = min(at, cur.Attachments[attMin].Offset)
		}
	}
	return at
}

// cloneAttributedText makes an owned copy of t so later slice reuse by the
// caller cannot mutate cached entries.
func cloneAttributedText(t *driver.AttributedText) driver.AttributedText {
	out := *t
	if len(t.Spans) > 0 {
		out.Spans = slices.Clone(t.Spans)
	}
	if len(t.Attachments) > 0 {
		out.Attachments = slices.Clone(t.Attachments)
	}
	if len(t.Origin) > 0 {
		out.Origin = slices.Clone(t.Origin)
	}
	return out
}

// sliceAttributedText returns t's byte slice [start:end] as a standalone
// AttributedText with spans and attachments shifted to start at 0.
func sliceAttributedText(t *driver.AttributedText, start, end int) driver.AttributedText {
	return t.Slice(start, end)
}

// planGrownChunks groups paragraph cuts in (from, len(text)) into chunks of
// at most grownChunkParagraphs paragraphs and grownChunkUnits UTF-16 units.
type grownChunkSpec struct {
	startByte  int
	endByte    int
	startUTF16 int
	endUTF16   int
	paragraphs int
}

func planGrownChunks(text string, spans []driver.TextSpan, indented bool, fromByte, fromUTF16 int) []grownChunkSpec {
	var cuts []int
	for i := fromByte + 1; i < len(text); i++ {
		if isParagraphCut(text, spans, indented, i) {
			cuts = append(cuts, i)
		}
	}
	if len(cuts) == 0 {
		return nil
	}
	var out []grownChunkSpec
	startByte := fromByte
	startUTF16 := fromUTF16
	curUTF16 := fromUTF16
	prevByte := fromByte
	paragraphs := 0
	for k, cut := range cuts {
		curUTF16 += utf16LenOf(text[prevByte:cut])
		prevByte = cut
		paragraphs++
		flush := k+1 == len(cuts)
		if !flush {
			nextUnits := curUTF16 - startUTF16 + utf16LenOf(text[cut:cuts[k+1]])
			if paragraphs >= grownChunkParagraphs || nextUnits > grownChunkUnits {
				flush = true
			}
		}
		if flush {
			out = append(out, grownChunkSpec{
				startByte:  startByte,
				endByte:    cut,
				startUTF16: startUTF16,
				endUTF16:   curUTF16,
				paragraphs: paragraphs,
			})
			startByte = cut
			startUTF16 = curUTF16
			paragraphs = 0
		}
	}
	return out
}

// prepare checks whether t grew from a remembered long text and, if so, reuses
// its finished paragraph pieces and prepares only the newly finished paragraphs
// and tail. On a text seen for the first time it records the text and returns
// (nil, false) so static texts are prepared whole with zero overhead.
func (c *grownCache[P, L]) prepare(t *driver.AttributedText) (*grownPrepared[P, L], bool) {
	u16Len, ok := grownEligible(t)
	if !ok {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowLocked()
	c.sweepLocked(now)
	gen := c.fontGenLocked()
	indented := t.Style.Indent > 0

	var (
		bestPieces []*grownPiece[P, L]
		bestEnd    int
		keptFrom   *grownEntry[P, L]
		grewFrom   *grownEntry[P, L]
		seenExact  bool
	)
	for _, g := range c.recent {
		if !grownSetsLike(&g.text, t, g.generation, gen) {
			continue
		}
		agree := grownAgreementBytes(&g.text, t)
		if len(g.text.Text) == len(t.Text) && agree == len(t.Text) {
			seenExact = true
		}
		again := len(g.text.Text) == len(t.Text) && agree == len(t.Text) && len(g.pieces) > 0
		if grewFrom == nil && agree >= g.settled && (len(g.text.Text) < len(t.Text) || again) {
			grewFrom = g
		}
		// Keep the longest prefix of existing pieces covered by agree whose
		// last cut is still a valid paragraph cut in t.
		n := 0
		for n < len(g.pieces) && g.pieces[n].endByte <= agree {
			n++
		}
		for n > 0 && !isParagraphCut(t.Text, t.Spans, indented, g.pieces[n-1].endByte) {
			n--
		}
		covered := 0
		if n > 0 {
			covered = g.pieces[n-1].endByte
		}
		if covered > bestEnd {
			bestEnd = covered
			bestPieces = g.pieces[:n]
			keptFrom = g
		}
	}

	makeRecord := func() *grownEntry[P, L] {
		return &grownEntry[P, L]{
			refs:       1,
			text:       cloneAttributedText(t),
			generation: gen,
			utf16Len:   u16Len,
			settled:    lastParagraphCut(t.Text, t.Spans, indented),
			touched:    now,
		}
	}

	// First sight: remember whole text without splitting; static text pays nothing.
	if grewFrom == nil {
		if !seenExact {
			c.rememberLocked(makeRecord(), nil, nil)
		}
		return nil, false
	}

	fromByte := 0
	fromUTF16 := 0
	pieces := make([]*grownPiece[P, L], 0, len(bestPieces)+4)
	for _, p := range bestPieces {
		pieces = append(pieces, c.retainPieceLocked(p))
		fromByte = p.endByte
		fromUTF16 = p.endUTF16
	}
	newSpecs := planGrownChunks(t.Text, t.Spans, indented, fromByte, fromUTF16)
	entry := makeRecord()
	if len(pieces) == 0 && len(newSpecs) == 0 {
		c.rememberLocked(entry, grewFrom, nil)
		return nil, false
	}
	for _, sp := range newSpecs {
		sub := sliceAttributedText(t, sp.startByte, sp.endByte)
		pieces = append(pieces, &grownPiece[P, L]{
			refs:       1,
			startByte:  sp.startByte,
			endByte:    sp.endByte,
			startUTF16: sp.startUTF16,
			endUTF16:   sp.endUTF16,
			paragraphs: sp.paragraphs,
			prepared:   c.ops.prepare(&sub),
		})
	}
	entry.pieces = pieces
	endByte := pieces[len(pieces)-1].endByte
	endUTF16 := pieces[len(pieces)-1].endUTF16

	tailText := sliceAttributedText(t, endByte, len(t.Text))
	tail := c.ops.prepare(&tailText)
	gp := &grownPrepared[P, L]{
		cache:          c,
		entry:          c.retainEntryLocked(entry),
		tail:           tail,
		tailStartByte:  endByte,
		tailStartUTF16: endUTF16,
	}
	c.rememberLocked(entry, grewFrom, keptFrom)
	return gp, true
}

func (c *grownCache[P, L]) rememberLocked(entry, replaceA, replaceB *grownEntry[P, L]) {
	kept := make([]*grownEntry[P, L], 0, min(len(c.recent)+1, grownRecentLimit))
	kept = append(kept, entry)
	for _, g := range c.recent {
		if g == replaceA || g == replaceB {
			c.releaseEntryLocked(g)
			continue
		}
		if len(kept) < grownRecentLimit {
			kept = append(kept, g)
		} else {
			c.releaseEntryLocked(g)
		}
	}
	c.recent = kept
}

// mergedPiecesLocked merges adjacent pieces that are stale (need re-typesetting)
// and hold no live native DirectWrite state, up to grownChunkParagraphs /
// grownChunkUnits, so width changes re-lay out long texts in a few chunks.
func (c *grownCache[P, L]) mergedPiecesLocked(entry *grownEntry[P, L], stale func(*grownPiece[P, L]) bool) []*grownPiece[P, L] {
	pieces := entry.pieces
	if len(pieces) <= 1 {
		return pieces
	}
	idle := func(p *grownPiece[P, L]) bool {
		if !stale(p) {
			return false
		}
		return c.ops.hasNativeState == nil || !c.ops.hasNativeState(p.prepared)
	}
	var out []*grownPiece[P, L]
	changed := false
	for i := 0; i < len(pieces); {
		first := pieces[i]
		j := i + 1
		if idle(first) {
			paras := first.paragraphs
			for j < len(pieces) && idle(pieces[j]) &&
				paras+pieces[j].paragraphs <= grownChunkParagraphs &&
				pieces[j].endUTF16-first.startUTF16 <= grownChunkUnits {
				paras += pieces[j].paragraphs
				j++
			}
		}
		if j == i+1 {
			if changed {
				out = append(out, first)
			}
		} else {
			if !changed {
				changed = true
				out = make([]*grownPiece[P, L], 0, len(pieces))
				out = append(out, pieces[:i]...)
			}
			group := pieces[i:j]
			merged := c.mergeGroupLocked(entry, group)
			for _, old := range group {
				c.releasePieceLocked(old)
			}
			out = append(out, merged)
		}
		i = j
	}
	if changed {
		entry.pieces = out
	}
	return entry.pieces
}

func (c *grownCache[P, L]) mergeGroupLocked(entry *grownEntry[P, L], group []*grownPiece[P, L]) *grownPiece[P, L] {
	first, last := group[0], group[len(group)-1]
	paras := 0
	for _, p := range group {
		paras += p.paragraphs
	}
	sub := sliceAttributedText(&entry.text, first.startByte, last.endByte)
	merged := &grownPiece[P, L]{
		refs:       1,
		startByte:  first.startByte,
		endByte:    last.endByte,
		startUTF16: first.startUTF16,
		endUTF16:   last.endUTF16,
		paragraphs: paras,
		prepared:   c.ops.prepare(&sub),
	}
	// Preserve cached measurements for widths every piece in group already measured.
	for _, cm := range first.measured {
		k := cm.key
		h := cm.val.height
		left, right := cm.val.left, cm.val.right
		allHave := true
		for _, p := range group[1:] {
			m, ok := p.measuredAt(k)
			if !ok {
				allHave = false
				break
			}
			h += m.height
			left = min(left, m.left)
			right = max(right, m.right)
		}
		if allHave {
			merged.measured = append(merged.measured, grownCachedMeasure{
				key: k,
				val: grownPieceMeasure{height: h, left: left, right: right},
			})
		}
	}
	return merged
}

// measurePieces measures all finished paragraph pieces of gp at maxWidth,
// returning their combined height and horizontal extent [left, right].
func (gp *grownPrepared[P, L]) measurePieces(maxWidth driver.Points) (height, left, right float32, ok bool) {
	c := gp.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	gp.entry.touched = c.nowLocked()
	k := makeGrownMeasureKey(maxWidth)
	pieces := c.mergedPiecesLocked(gp.entry, func(p *grownPiece[P, L]) bool {
		_, hit := p.measuredAt(k)
		return !hit
	})
	left = float32(math.Inf(1))
	right = float32(math.Inf(-1))
	anyMeasured := false
	for _, p := range pieces {
		m, hit := p.measuredAt(k)
		if !hit {
			var measuredOK bool
			m, measuredOK = c.ops.measurePiece(p.prepared, maxWidth)
			if !measuredOK {
				continue
			}
			p.recordMeasure(k, m)
		}
		height += m.height
		left = min(left, m.left)
		right = max(right, m.right)
		anyMeasured = true
	}
	return height, left, right, anyMeasured
}

// layoutPieces lays out all finished paragraph pieces of gp at width, returning
// retained layouts stacked by yOffset and the y coordinate where tail starts.
func (gp *grownPrepared[P, L]) layoutPieces(width driver.Points) ([]grownLaidPiece[L], float32) {
	c := gp.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	gp.entry.touched = c.nowLocked()
	wBits := math.Float32bits(max(float32(width), 0))
	pieces := c.mergedPiecesLocked(gp.entry, func(p *grownPiece[P, L]) bool {
		return !p.hasLaid || p.laidWidth != wBits
	})
	out := make([]grownLaidPiece[L], 0, len(pieces))
	var y float32
	for _, p := range pieces {
		if !p.hasLaid || p.laidWidth != wBits {
			laid, h, ok := c.ops.layoutPiece(p.prepared, width)
			if !ok {
				continue
			}
			if p.hasLaid && c.ops.releaseLayout != nil {
				c.ops.releaseLayout(p.laid)
			}
			p.laid = laid
			p.laidWidth = wBits
			p.laidHeight = h
			p.hasLaid = true
		}
		if c.ops.retainLayout != nil {
			c.ops.retainLayout(p.laid)
		}
		out = append(out, grownLaidPiece[L]{
			layout:     p.laid,
			startByte:  p.startByte,
			endByte:    p.endByte,
			startUTF16: p.startUTF16,
			endUTF16:   p.endUTF16,
			yOffset:    y,
			height:     p.laidHeight,
		})
		y += p.laidHeight
	}
	return out, y
}

// release drops gp's tail and its reference to entry.
func (gp *grownPrepared[P, L]) release() {
	if gp.released {
		return
	}
	gp.released = true
	c := gp.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ops.releasePrep != nil {
		c.ops.releasePrep(gp.tail)
	}
	if gp.entry != nil {
		c.releaseEntryLocked(gp.entry)
		gp.entry = nil
	}
}
