package android

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestActiveDescendantCapabilityAndJavaContract(t *testing.T) {
	protocolSrc, err := os.ReadFile(filepath.Join("java", "dev", "oneo", "nsgo", "Protocol.java"))
	if err != nil {
		t.Fatal(err)
	}
	if m := regexp.MustCompile(`static final int CAP_ACTIVE_DESCENDANT = (\d+);`).FindSubmatch(protocolSrc); m == nil || string(m[1]) != strconv.Itoa(capActiveDescendant) {
		t.Fatalf("Protocol.java CAP_ACTIVE_DESCENDANT = %q, want %d", m, capActiveDescendant)
	}
	viewSrc, err := os.ReadFile(filepath.Join("java", "dev", "oneo", "nsgo", "NsgoView.java"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(viewSrc)
	for _, want := range []string{
		"Protocol.CAP_ACTIVE_DESCENDANT",
		"n.activeDescendant = in.readInt();",
		"n.controls[i] = in.readInt();",
		"batchActiveChanged.add(n);",
		"announceForAccessibility(text);",
	} {
		if !strings.Contains(src, want) {
			t.Fatalf("NsgoView.java missing %q", want)
		}
	}
}

func TestWriteViewPropsActiveDescendantAndControls(t *testing.T) {
	controls := []driver.NodeID{11, 22}
	props := driver.ViewProps{
		ScrollTarget:     9,
		PanScrollHandoff: true,
		ActiveDescendant: 33,
		Controls:         &controls,
	}
	var legacy, modern writer
	writeViewPropsFull(&legacy, &props, true, true, false)
	writeViewPropsFull(&modern, &props, true, true, true)

	// ActiveDescendant (4) + Controls count (4) + 2 control IDs (8) = 16 extra bytes.
	if len(modern.buf) != len(legacy.buf)+16 {
		t.Fatalf("modern props len = %d, want legacy (%d) + 16", len(modern.buf), len(legacy.buf))
	}
	r := reader{modern.buf[len(legacy.buf):]}
	if got := driver.NodeID(r.u32()); got != 33 {
		t.Fatalf("encoded ActiveDescendant = %d, want 33", got)
	}
	if got := r.u32(); got != 2 {
		t.Fatalf("encoded Controls count = %d, want 2", got)
	}
	if got0, got1 := driver.NodeID(r.u32()), driver.NodeID(r.u32()); got0 != 11 || got1 != 22 {
		t.Fatalf("encoded Controls = [%d %d], want [11 22]", got0, got1)
	}

	// Clearing both writes 0 active descendant and 0 controls.
	var clearedLegacy, clearedModern writer
	cleared := driver.ViewProps{ScrollTarget: 9, PanScrollHandoff: true}
	writeViewPropsFull(&clearedLegacy, &cleared, true, true, false)
	writeViewPropsFull(&clearedModern, &cleared, true, true, true)
	if len(clearedModern.buf) != len(clearedLegacy.buf)+8 {
		t.Fatalf("cleared props len = %d, want legacy (%d) + 8", len(clearedModern.buf), len(clearedLegacy.buf))
	}
	r = reader{clearedModern.buf[len(clearedLegacy.buf):]}
	if got := r.u32(); got != 0 {
		t.Fatalf("cleared ActiveDescendant = %d, want 0", got)
	}
	if got := r.u32(); got != 0 {
		t.Fatalf("cleared Controls count = %d, want 0", got)
	}
}
