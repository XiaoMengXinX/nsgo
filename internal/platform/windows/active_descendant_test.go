//go:build windows

package windows

import (
	"testing"
	"unsafe"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestNativeControllerForAndActiveDescendant(t *testing.T) {
	listbox := &view{id: 1, props: driver.ViewProps{Role: driver.RoleListbox, Label: "Suggestions"}}
	status := &view{id: 2, props: driver.ViewProps{Role: driver.RoleStatus, Label: "2 results"}}
	opt0 := &view{id: 3, props: driver.ViewProps{Role: driver.RoleOption, Label: "Alpha"}}
	opt1 := &view{id: 4, props: driver.ViewProps{Role: driver.RoleOption, Label: "Alpine"}}
	controls := []driver.NodeID{listbox.id, status.id}
	field := &view{
		id:   5,
		kind: driver.KindInput,
		props: driver.ViewProps{
			Role:             driver.RoleCombobox,
			Label:            "Search",
			ActiveDescendant: opt0.id,
			Controls:         &controls,
		},
	}
	w := &window{
		views:        []*view{nil, listbox, status, opt0, opt1, field},
		controlFocus: field,
	}
	provider := w.element(field.id, 0)

	// ControllerFor returns a SAFEARRAY of IRawElementProviderSimple* in declared order.
	var value variant
	if code := uiaGetPropertyValue(&provider.simple, propControllerFor, &value); code != sOK || value.vt != vtUnknown|vtArray {
		t.Fatalf("ControllerFor = %+v, code %x, want vtUnknown|vtArray", value, code)
	}
	arr := uintptr(value.val)
	var slotsPtr *uintptr
	if ret, _, _ := safeArrayAccessData.Call(arr, uintptr(unsafe.Pointer(&slotsPtr))); ret != 0 {
		t.Fatalf("SafeArrayAccessData failed: %x", ret)
	}
	slots := unsafe.Slice(slotsPtr, 2)
	want0 := uintptr(unsafe.Pointer(&w.element(listbox.id, 0).simple))
	want1 := uintptr(unsafe.Pointer(&w.element(status.id, 0).simple))
	if slots[0] != want0 || slots[1] != want1 {
		t.Fatalf("ControllerFor slots = [%x %x], want [%x %x]", slots[0], slots[1], want0, want1)
	}
	safeArrayUnaccessData.Call(arr)
	safeArrayDestroy.Call(arr)

	// Active-descendant announcement speaks the active option without moving focus or selection.
	var notified []struct {
		id       driver.NodeID
		text     string
		activity string
	}
	prevHook := uiaNotifyHook
	uiaNotifyHook = func(el *uiaElement, text, activity string) {
		notified = append(notified, struct {
			id       driver.NodeID
			text     string
			activity string
		}{el.id, text, activity})
	}
	defer func() { uiaNotifyHook = prevHook }()

	w.uiaAnnounceActiveDescendant(field, nil)
	if len(notified) != 1 || notified[0].id != opt0.id || notified[0].text != "Alpha" || notified[0].activity != "nsgo.activeDescendant" {
		t.Fatalf("first active notification = %+v", notified)
	}
	// Keyboard focus stays on the input, and option Selected stays false.
	var focused variant
	uiaGetPropertyValue(&provider.simple, propHasKeyboardFocus, &focused)
	if focused.vt != vtBool || focused.val == 0 {
		t.Fatalf("input HasKeyboardFocus = %+v, want true", focused)
	}
	if w.element(opt0.id, 0).spec(opt0).selected {
		t.Fatal("active option erroneously marked Selected")
	}

	// Switch active descendant to opt1.
	field.props.ActiveDescendant = opt1.id
	w.uiaAnnounceActiveDescendant(field, nil)
	if len(notified) != 2 || notified[1].id != opt1.id || notified[1].text != "Alpine" {
		t.Fatalf("second active notification = %+v", notified)
	}

	// Batch deduplication skips repeating an explicit ItemAnnounce text.
	w.uiaAnnounceActiveDescendant(field, map[string]bool{"Alpine": true})
	if len(notified) != 2 {
		t.Fatalf("duplicate notification emitted: %+v", notified)
	}

	// Unmounting a controlled target omits it; clearing Controls returns vtEmpty.
	status.deleted = true
	value = variant{}
	if code := uiaGetPropertyValue(&provider.simple, propControllerFor, &value); code != sOK || value.vt != vtUnknown|vtArray {
		t.Fatalf("partial ControllerFor = %+v, code %x", value, code)
	}
	arr = uintptr(value.val)
	if ret, _, _ := safeArrayAccessData.Call(arr, uintptr(unsafe.Pointer(&slotsPtr))); ret != 0 {
		t.Fatalf("SafeArrayAccessData partial failed: %x", ret)
	}
	if unsafe.Slice(slotsPtr, 1)[0] != want0 {
		t.Fatal("partial ControllerFor did not keep remaining live target")
	}
	safeArrayUnaccessData.Call(arr)
	safeArrayDestroy.Call(arr)

	field.props.Controls = nil
	field.props.ActiveDescendant = 0
	value = variant{}
	uiaGetPropertyValue(&provider.simple, propControllerFor, &value)
	if value.vt != vtEmpty {
		t.Fatalf("cleared ControllerFor vt = %d, want vtEmpty", value.vt)
	}
	w.uiaAnnounceActiveDescendant(field, nil)
	if len(notified) != 2 {
		t.Fatalf("cleared ActiveDescendant emitted notification: %+v", notified)
	}
}
