package android

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/testhost"
)

// TestInputFieldCompositionEndsBeforeBlur compiles and runs the real Android
// InputField.java on the host JVM to verify composition teardown on blur,
// disable or read-only (#1563), in-place focused setValue, and native
// Editable.replace selection replacement (InputField.insertText, #4599).
func TestInputFieldCompositionEndsBeforeBlur(t *testing.T) {
	runJavaAlgorithm(t, "inputfield", "InputFieldCheck", nil, "Protocol", "InputField")
}

// TestInsertTextProtocolMatchesDriver verifies that Protocol.java's
// ITEM_INSERT_TEXT constant matches driver.ItemInsertText and that
// NsgoView.java dispatches it to InputField.insertText.
func TestInsertTextProtocolMatchesDriver(t *testing.T) {
	testhost.RequireSource(t)

	protoBytes, err := os.ReadFile(filepath.Join("java", "dev", "oneo", "nsgo", "Protocol.java"))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`static final int ITEM_INSERT_TEXT = (\d+);`)
	m := re.FindSubmatch(protoBytes)
	if m == nil {
		t.Fatal("Protocol.java missing ITEM_INSERT_TEXT")
	}
	got, err := strconv.Atoi(string(m[1]))
	if err != nil || got != int(driver.ItemInsertText) {
		t.Fatalf("Protocol.java ITEM_INSERT_TEXT = %q, want %d", string(m[1]), int(driver.ItemInsertText))
	}

	viewBytes, err := os.ReadFile(filepath.Join("java", "dev", "oneo", "nsgo", "NsgoView.java"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(viewBytes), "case Protocol.ITEM_INSERT_TEXT:") {
		t.Fatal("NsgoView.java does not handle Protocol.ITEM_INSERT_TEXT")
	}
}
