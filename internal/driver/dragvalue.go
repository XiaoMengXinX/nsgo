package driver

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"slices"
	"strings"
)

// DragActions is a bitmask of operations a desktop drag session offers
// (DragSessionConfig.Actions) or a drop target accepts
// (ViewProps.DropValueActions).
type DragActions uint8

const (
	DragActionCopy DragActions = 1 << iota
	DragActionMove
	DragActionLink
)

// String returns the action mask's names joined by "|", or "none" when zero.
func (a DragActions) String() string {
	var parts []string
	if a&DragActionCopy != 0 {
		parts = append(parts, "copy")
	}
	if a&DragActionMove != 0 {
		parts = append(parts, "move")
	}
	if a&DragActionLink != 0 {
		parts = append(parts, "link")
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, "|")
}

// EffectiveDragActions normalizes a source's offered actions: zero defaults to
// DragActionCopy.
func EffectiveDragActions(a DragActions) DragActions {
	a &= DragActionCopy | DragActionMove | DragActionLink
	if a == 0 {
		return DragActionCopy
	}
	return a
}

// NegotiateDragAction selects one single action from offered that accepted
// permits (zero accepted permits any offered action). Returns 0 when no action
// matches. Move is chosen only when both offered and permitted; otherwise Copy,
// then Link.
func NegotiateDragAction(offered, accepted DragActions) DragActions {
	offered &= DragActionCopy | DragActionMove | DragActionLink
	if offered == 0 {
		return 0
	}
	avail := offered
	if accepted != 0 {
		avail &= accepted
	}
	switch {
	case avail&DragActionMove != 0:
		return DragActionMove
	case avail&DragActionCopy != 0:
		return DragActionCopy
	case avail&DragActionLink != 0:
		return DragActionLink
	default:
		return 0
	}
}

// DragActionOperation converts a single DragActions bit into a DragOperation*
// constant (DragOperationNone when zero).
func DragActionOperation(a DragActions) int {
	switch {
	case a&DragActionMove != 0:
		return DragOperationMove
	case a&DragActionCopy != 0:
		return DragOperationCopy
	case a&DragActionLink != 0:
		return DragOperationLink
	default:
		return DragOperationNone
	}
}

// DragEndReason explains how a desktop drag session ended (DragSessionEnd.Reason).
type DragEndReason uint8

const (
	DragEndCompleted DragEndReason = iota
	DragEndNoTarget
	DragEndCancelled
	DragEndFailed
)

// String returns the reason's name.
func (r DragEndReason) String() string {
	switch r {
	case DragEndCompleted:
		return "completed"
	case DragEndNoTarget:
		return "no-target"
	case DragEndCancelled:
		return "cancelled"
	case DragEndFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// DragSessionConfig configures an ItemStartDrag or ItemCancelDrag command.
type DragSessionConfig struct {
	SessionID uint64
	Type      string
	Data      []byte
	Actions   DragActions
	Image     ImageSource
	Hotspot   Point
}

// ValueDragPayload carries session metadata and payload bytes on
// EventValueDragEnter, EventValueDragMove, EventValueDragLeave and
// EventValueDrop (in Event.Data).
type ValueDragPayload struct {
	SessionID uint64
	Data      []byte
	Actions   DragActions
	Operation int
}

// DragSessionEnd is the payload of EventDragSessionEnd (in Event.Data).
type DragSessionEnd struct {
	SessionID uint64
	Operation int
	Reason    DragEndReason
}

// DragValue is an application-defined payload framed across processes over a
// platform's native drag-and-drop protocol.
type DragValue struct {
	Type string
	Data []byte
}

// Equal reports whether v and other carry the same Type and Data bytes.
func (v DragValue) Equal(other DragValue) bool {
	return v.Type == other.Type && bytes.Equal(v.Data, other.Data)
}

// DropValueTypeList returns the payload Type names the view accepts, or nil
// when any type is accepted (or the view does not accept value drops).
func (p *ViewProps) DropValueTypeList() []string {
	if p == nil || p.DropValueTypes == nil {
		return nil
	}
	return *p.DropValueTypes
}

// AcceptsValueDrop reports whether a view with props p accepts a desktop value
// drag of valueType: it listens for value drops, is enabled, and either accepts
// any type (empty DropValueTypes) or lists valueType.
func AcceptsValueDrop(p *ViewProps, valueType string) bool {
	if p == nil || !p.AcceptsValueDrop || p.Disabled || valueType == "" {
		return false
	}
	types := p.DropValueTypeList()
	if len(types) == 0 {
		return true
	}
	return slices.Contains(types, valueType)
}

// MatchesValueDropType reports whether a view with props p would accept
// valueType regardless of its Disabled state. Backends use it during hit
// testing so a disabled drop target blocks an ancestor only when the disabled
// target itself matches the dragged type.
func MatchesValueDropType(p *ViewProps, valueType string) bool {
	if p == nil || !p.AcceptsValueDrop || valueType == "" {
		return false
	}
	types := p.DropValueTypeList()
	if len(types) == 0 {
		return true
	}
	return slices.Contains(types, valueType)
}

// MatchesValueDrop reports whether a view with props p matches valueType and
// offered actions regardless of its Disabled state, returning the negotiated
// single action. Backends use it during hit testing so a disabled target blocks
// an ancestor only when it matches both the dragged type and offered actions.
func MatchesValueDrop(p *ViewProps, valueType string, offered DragActions) (DragActions, bool) {
	if !MatchesValueDropType(p, valueType) {
		return 0, false
	}
	act := NegotiateDragAction(offered, p.DropValueActions)
	if act == 0 {
		return 0, false
	}
	return act, true
}

// DragValueMIMEPrefix namespaces application-defined value-drag MIME types on
// X11/Wayland (GTK4 GdkContentProvider / GdkDrop). Hex-encoding the app's Type
// yields a valid RFC 6838 MIME type for any UTF-8 Type string and avoids
// colliding with external apps' standard MIME types.
const DragValueMIMEPrefix = "application/x-nsgo-value."

// EncodeDragValueMIME encodes a non-empty payload Type as a valid MIME type
// under DragValueMIMEPrefix, or returns "" when valueType is empty.
func EncodeDragValueMIME(valueType string) string {
	if valueType == "" {
		return ""
	}
	return DragValueMIMEPrefix + hex.EncodeToString([]byte(valueType))
}

// DecodeDragValueMIME decodes a MIME type produced by EncodeDragValueMIME back
// to the original payload Type.
func DecodeDragValueMIME(mime string) (string, bool) {
	rest, ok := strings.CutPrefix(mime, DragValueMIMEPrefix)
	if !ok || rest == "" {
		return "", false
	}
	raw, err := hex.DecodeString(rest)
	if err != nil || len(raw) == 0 {
		return "", false
	}
	return string(raw), true
}

// DragValuePasteboardType is the custom pasteboard / clipboard format name
// carrying a framed DragValue payload on macOS (NSPasteboard) and Windows.
const DragValuePasteboardType = "dev.nsgo.drag-value"

// EncodeDragValuePayload frames v as [4-byte big-endian len(Type)][Type][Data].
// Returns nil when v.Type is empty.
func EncodeDragValuePayload(v DragValue) []byte {
	if v.Type == "" {
		return nil
	}
	out := make([]byte, 4+len(v.Type)+len(v.Data))
	binary.BigEndian.PutUint32(out[:4], uint32(len(v.Type)))
	copy(out[4:], v.Type)
	copy(out[4+len(v.Type):], v.Data)
	return out
}

// DecodeDragValuePayload decodes a byte slice framed by EncodeDragValuePayload,
// returning a freshly owned DragValue copy.
func DecodeDragValuePayload(raw []byte) (DragValue, bool) {
	if len(raw) < 4 {
		return DragValue{}, false
	}
	typeLen := int(binary.BigEndian.Uint32(raw[:4]))
	if typeLen <= 0 || len(raw)-4 < typeLen {
		return DragValue{}, false
	}
	vType := string(raw[4 : 4+typeLen])
	rest := raw[4+typeLen:]
	var data []byte
	if len(rest) > 0 {
		data = bytes.Clone(rest)
	}
	return DragValue{Type: vType, Data: data}, true
}
