//go:build android || nsgoandroidhost

package android

import (
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestEncodeBatchDefaultsAndItemActiveDescendantGated(t *testing.T) {
	controls := []driver.NodeID{14, 15}
	props := driver.ViewProps{
		ScrollTarget:     9,
		PanScrollHandoff: true,
		ActiveDescendant: 21,
		Controls:         &controls,
	}
	batch := &driver.MountBatch{
		Root: 1,
		Items: []driver.MountItem{
			{Kind: driver.ItemViewProps, ID: 7, ViewProps: &props},
		},
	}

	var prevBatch, modernBatch writer
	encodeBatchFull(&prevBatch, batch, true, true, true, false, false, false, false, false, nil, "", nil, nil, nil, nil)
	encodeBatchFull(&modernBatch, batch, true, true, true, true, false, false, false, false, nil, "", nil, nil, nil, nil)

	// Defaults ViewProps gains 8 bytes (activeDescendant=0, controls len=0); ItemViewProps gains 16 bytes.
	if len(modernBatch.buf) != len(prevBatch.buf)+24 {
		t.Fatalf("modern batch len = %d, want prevBatch (%d) + 24", len(modernBatch.buf), len(prevBatch.buf))
	}
}
