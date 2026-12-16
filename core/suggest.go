package core

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// SuggestTrigger is a text that starts a query, such as "@" for mentions or "/" for commands.
type SuggestTrigger struct {
	// Text starts the query, "@" when empty.
	Text string
	// AllowSpaces lets a query contain spaces.
	AllowSpaces bool
	// AllowedPrefixes are what may precede Text besides a line's start, a space when nil.
	AllowedPrefixes []string
	// AtStart opens a query only on the trigger that starts the field's text, such as a command's "/", which may then come again in the query; AllowedPrefixes and later lines' starts do not count.
	AtStart bool
}

// SuggestOptions tune a Suggest.
type SuggestOptions struct {
	// Triggers start queries, "@" alone when empty. Their texts are distinct; where several could open at the caret, the one nearest it does.
	Triggers []SuggestTrigger
	// OnOpen and OnClose hear a query start and end.
	OnOpen, OnClose func()
	// OnAccept, when set, replaces Input's default text edit on Accept so a custom editor can replace UTF-16 range [from, to) with text or an inline token.
	OnAccept func(from, to int, text string)
}

// Suggest follows a trigger query in a text field, such as a mention after "@" or a command after "/", and replaces it with the text a list beside the field accepts. It holds no rows: base.SuggestList shows them. Pass it to the field's Input.Suggest. It is created in the field's owner scope and is safe on that scope's engine goroutine, like signals and the rest of the reactive graph.
type Suggest struct {
	cx   *Scope
	opts SuggestOptions

	open             *Signal[bool]
	trigger          *Signal[string]
	query            *Signal[string]
	anchor           *Signal[Bounds]
	activeDescendant *Signal[*Ref]
	controls         *Signal[[]*Ref]
	// focused and composing follow the field's keyboard focus and an input method's composition in it: a query is open only while the field has the focus, and a list takes no keys while something composes.
	focused, composing *Signal[bool]

	value     string
	selection TextRange
	from, to  int
	// dismissed is the offset of the trigger Escape, Close or Accept closed, or -1: the query stays closed on that trigger, moved by edits before it, while its match holds, as base/richeditor's Suggestion does.
	dismissed int
	// t and n are the field the Suggest is bound to.
	t *Tree
	n *node
}

// NewSuggest creates a suggestion state for a field in cx's scope.
func NewSuggest(cx *Scope, o SuggestOptions) *Suggest {
	o.Triggers = suggestTriggers(o.Triggers)
	return &Suggest{cx: cx, opts: o, open: NewSignal(cx, false), trigger: NewSignal(cx, ""), query: NewSignal(cx, ""), anchor: NewSignal(cx, Bounds{}),
		activeDescendant: NewSignal[*Ref](cx, nil), controls: NewSignalFunc[[]*Ref](cx, nil, slices.Equal[[]*Ref]),
		focused: NewSignal(cx, false), composing: NewSignal(cx, false), dismissed: -1}
}

// Open reports whether a query is active: the field has the focus, and its caret, with no selection, follows a trigger with nothing between them that ends the query.
func (s *Suggest) Open() bool { return s != nil && s.open.Get() }

// Trigger is the Text of the trigger the open query follows, or of the last one that opened.
func (s *Suggest) Trigger() string { return s.trigger.Get() }

// Query is the text after the trigger and before the caret.
func (s *Suggest) Query() string { return s.query.Get() }

// Anchor is the caret's latest page bounds, suitable for Overlay.AnchorBounds.
func (s *Suggest) Anchor() Bounds { return s.anchor.Get() }

// Composing reports whether an input method composes in the field, when a list leaves the keys to it.
func (s *Suggest) Composing() bool { return s != nil && s.composing.Get() }

// ActiveDescendant returns the highlighted suggestion option's ref reported by
// the attached suggestion list, or nil when none is active.
func (s *Suggest) ActiveDescendant() *Ref {
	if s == nil {
		return nil
	}
	return s.activeDescendant.Get()
}

// SetActiveDescendant updates the active suggestion option's ref reported to
// the field attached to s.
func (s *Suggest) SetActiveDescendant(ref *Ref) {
	if s == nil {
		return
	}
	s.activeDescendant.Set(ref)
}

// Controls returns the refs of the suggestion popup elements controlled by the
// field attached to s, in declared order.
func (s *Suggest) Controls() []*Ref {
	if s == nil {
		return nil
	}
	return s.controls.Get()
}

// SetControls updates the controlled suggestion popup refs reported to the
// field attached to s.
func (s *Suggest) SetControls(refs []*Ref) {
	if s == nil {
		return
	}
	s.controls.Set(slices.Clone(refs))
}

// Accept replaces the trigger and the query with text, puts the caret after it and closes the query, dismissing the trigger as Close does, so a text that starts with the trigger, such as "@alice", does not reopen it. An uncontrolled field takes the text itself, a controlled one through its OnChange. When SuggestOptions.OnAccept is set, it runs with the UTF-16 range [from, to) instead of editing an Input.
func (s *Suggest) Accept(text string) {
	if !s.Open() {
		return
	}
	if s.opts.OnAccept != nil {
		from, to := s.from, s.to
		s.dismissed = from
		s.close()
		s.opts.OnAccept(from, to, text)
		return
	}
	start := UTF16Offset(s.value, s.from)
	end := UTF16Offset(s.value, s.to)
	if start < 0 || end < start || start > len(s.value) || end > len(s.value) {
		return
	}
	value := s.value[:start] + text + s.value[end:]
	caret := s.from + UTF16Len(text)
	s.value, s.selection = value, TextRange{Start: caret, End: caret}
	s.dismissed = s.from
	s.close()
	t, n := s.t, s.n
	if n == nil || n.deleted || n.input == nil {
		return
	}
	// An uncontrolled field takes the text itself; a controlled one gets it through OnChange, as the user's edits.
	if in := n.input; in.valueFn == nil {
		in.value = value
		t.markResolve(n)
	}
	if n.h.change != nil {
		n.h.change(value)
	}
	// After the value, which the commit sends before its commands.
	t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemSelection, ID: n.id, Selection: s.selection})
	t.changed = true
}

// Feed reports a custom editor's text and UTF-16 selection after a user edit or caret move, preserving any dismissed trigger across edits before it.
func (s *Suggest) Feed(value string, selection TextRange) {
	if s == nil {
		return
	}
	s.dismissed = mapOffset(s.dismissed, s.value, value)
	s.value = value
	n := UTF16Len(value)
	s.selection = TextRange{Start: max(0, min(selection.Start, n)), End: max(0, min(selection.End, n))}
	s.update()
}

// Sync reports a custom editor's text set by the app, closing any active query.
func (s *Suggest) Sync(value string) {
	if s == nil {
		return
	}
	s.sync(value)
}

// SetAnchor updates the caret's page bounds for a custom editor.
func (s *Suggest) SetAnchor(bounds Bounds) {
	if s == nil {
		return
	}
	s.anchor.Set(bounds)
}

// SetFocused reports a custom editor's focus state, closing any active query on blur.
func (s *Suggest) SetFocused(on bool) {
	if s == nil {
		return
	}
	s.focus(on)
}

// SetComposing reports whether an input method is composing in a custom editor.
func (s *Suggest) SetComposing(on bool) {
	if s == nil {
		return
	}
	s.compose(on)
}

// Close ends an active query without changing the field. It stays closed on the trigger it closed, however the query grows or the caret moves within it, until that match ends or a trigger starts elsewhere.
func (s *Suggest) Close() {
	if s.open.GetUntracked() {
		s.dismissed = s.from
	}
	s.close()
}

func (s *Suggest) close() {
	if !s.open.GetUntracked() {
		return
	}
	s.open.Set(false)
	if s.opts.OnClose != nil {
		s.opts.OnClose()
	}
}

// bind attaches the Suggest to field n.
func (s *Suggest) bind(t *Tree, n *node) { s.t, s.n = t, n }

// unbind follows field n leaving the tree, which hears no blur: the query it had ends, as on a blur, unless the Suggest is another field's by now.
func (s *Suggest) unbind(n *node) {
	if s.n != n {
		return
	}
	s.n = nil
	s.focus(false)
}

// changed follows the user's edit.
func (s *Suggest) changed(value string) {
	s.dismissed = mapOffset(s.dismissed, s.value, value)
	s.setValue(value)
	s.update()
}

// sync follows a value the app set, such as a draft it cleared on sending: the query the user typed ends with it, and the next edit or caret move starts another.
func (s *Suggest) sync(value string) {
	if value == s.value {
		return
	}
	s.dismissed = -1
	s.setValue(value)
	s.close()
}

// mapOffset follows UTF-16 offset at from text old to next, an edit between them: an offset before the edit stays, one after it moves by the edit's length, and one the edit replaced is -1, as is -1 itself.
func mapOffset(at int, old, next string) int {
	if at < 0 || old == next {
		return at
	}
	p := 0
	for p < len(old) && p < len(next) && old[p] == next[p] {
		p++
	}
	q := 0
	for q < len(old)-p && q < len(next)-p && old[len(old)-1-q] == next[len(next)-1-q] {
		q++
	}
	// Byte by byte the ends may split a rune; back them off to rune starts.
	for p > 0 && p < len(old) && !utf8.RuneStart(old[p]) {
		p--
	}
	for q > 0 && !utf8.RuneStart(old[len(old)-q]) {
		q--
	}
	start, end := UTF16Len(old[:p]), UTF16Len(old[:len(old)-q])
	switch {
	case at < start:
		return at
	case at >= end:
		return at + UTF16Len(next) - UTF16Len(old)
	}
	return -1
}

func (s *Suggest) setValue(value string) {
	s.value = value
	if n := UTF16Len(value); s.selection.End > n {
		s.selection = TextRange{Start: n, End: n}
	}
}

func (s *Suggest) selectionChanged(r TextRange) {
	s.selection = r
	s.update()
}

func (s *Suggest) caretMoved(e CaretEvent) { s.anchor.Set(e.Page) }

// focus follows the field's keyboard focus; the list closes as it leaves.
func (s *Suggest) focus(on bool) {
	s.focused.Set(on)
	if !on {
		s.composing.Set(false)
		s.close()
	}
}

// compose follows an input method's composition in the field.
func (s *Suggest) compose(on bool) { s.composing.Set(on) }

func (s *Suggest) update() {
	if !s.focused.GetUntracked() || s.selection.Start != s.selection.End {
		s.close()
		return
	}
	from, to, query, trigger, ok := suggestionRange(s.value, s.selection.End, s.opts.Triggers)
	if !ok {
		s.dismissed = -1
		s.close()
		return
	}
	if from == s.dismissed {
		s.close()
		return
	}
	s.dismissed = -1
	s.from, s.to = from, to
	// One batch, so what reads the trigger and the query sees them change together.
	s.cx.Batch(func() {
		s.trigger.Set(trigger)
		s.query.Set(query)
	})
	if !s.open.GetUntracked() {
		s.open.Set(true)
		if s.opts.OnOpen != nil {
			s.opts.OnOpen()
		}
	}
}

// suggestTriggers is triggers with their defaults: "@" alone when empty, and "@" for an empty Text.
func suggestTriggers(triggers []SuggestTrigger) []SuggestTrigger {
	if len(triggers) == 0 {
		return []SuggestTrigger{{Text: "@"}}
	}
	out := slices.Clone(triggers)
	for i := range out {
		if out[i].Text == "" {
			out[i].Text = "@"
		}
	}
	return out
}

// suggestionRange finds the query at caret in value: of the triggers that could open there, the one nearest the caret, the first listed when two start at the same place.
func suggestionRange(value string, caret int, triggers []SuggestTrigger) (from, to int, query, trigger string, ok bool) {
	if caret < 0 || caret > UTF16Len(value) {
		return
	}
	before := value[:UTF16Offset(value, caret)]
	at := -1
	for _, t := range suggestTriggers(triggers) {
		i, q, found := triggerQuery(before, t)
		if found && i > at {
			at, query, trigger = i, q, t.Text
		}
	}
	if at < 0 {
		return 0, 0, "", "", false
	}
	return UTF16Len(before[:at]), caret, query, trigger, true
}

// triggerQuery finds t's query that ends text, the byte offset of its trigger and the query, as a Suggest with t alone would.
func triggerQuery(text string, t SuggestTrigger) (at int, query string, ok bool) {
	at = strings.LastIndex(text, t.Text)
	if t.AtStart {
		// The text's own start, however often the trigger comes again in the query.
		at = -1
		if strings.HasPrefix(text, t.Text) {
			at = 0
		}
	}
	if at < 0 {
		return
	}
	prefix := text[:at]
	// A line's start always is, as base/richeditor's Suggestion takes a text block's.
	allowed := prefix == "" || strings.HasSuffix(prefix, "\n")
	if t.AllowedPrefixes == nil {
		allowed = allowed || strings.HasSuffix(prefix, " ")
	}
	for _, p := range t.AllowedPrefixes {
		if strings.HasSuffix(prefix, p) {
			allowed = true
			break
		}
	}
	if !allowed {
		return
	}
	query = text[at+len(t.Text):]
	if !t.AllowSpaces && strings.ContainsAny(query, " \n\t") {
		return at, "", false
	}
	return at, query, true
}
