package android

import (
	"encoding/binary"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTextRPCIgnoresDuplicateAndUnknownReplies(t *testing.T) {
	writes := make(chan uint64, 1)
	rpc := newTextRPC(func(data []byte, _ time.Time) error {
		r := reader{data}
		writes <- r.u64()
		return nil
	})
	defer rpc.close()
	request := func() (<-chan textReply, uint64) {
		t.Helper()
		result := make(chan textReply, 1)
		go func() {
			_, reply := rpc.call(textMeasure, time.Second, func(*writer) {})
			result <- reply
		}()
		select {
		case id := <-writes:
			return result, id
		case <-time.After(time.Second):
			t.Fatal("the text request was not sent")
			return nil, 0
		}
	}
	first, id := request()
	if rpc.complete(id+1, textMeasure, textReply{data: []byte{8}}) {
		t.Fatal("an unknown ID was accepted")
	}
	if !rpc.complete(id, textMeasure, textReply{data: []byte{1}}) {
		t.Fatal("the matching reply was dropped")
	}
	if rpc.complete(id, textMeasure, textReply{data: []byte{2}}) {
		t.Fatal("the duplicate reply was accepted")
	}
	if got := <-first; got.err != nil || string(got.data) != "\x01" {
		t.Fatalf("first reply = %v, %v", got.data, got.err)
	}
	second, next := request()
	if next == id || rpc.complete(id, textMeasure, textReply{}) {
		t.Fatal("a stale reply could reach a new request")
	}
	rpc.complete(next, textLines, textReply{data: []byte{3}})
	if got := <-second; got.err == nil || len(got.data) != 0 {
		t.Fatalf("a reply for another operation was returned: %+v", got)
	}
}

func TestTextRPCDeadlinesCoverAWriteAndAMissingReply(t *testing.T) {
	for _, blockWrite := range []bool{false, true} {
		name := "missing reply"
		if blockWrite {
			name = "blocked write"
		}
		t.Run(name, func(t *testing.T) {
			entered := make(chan struct{})
			resume := make(chan struct{})
			defer close(resume)
			rpc := newTextRPC(func([]byte, time.Time) error {
				close(entered)
				if blockWrite {
					<-resume
				}
				return nil
			})
			defer rpc.close()
			result := make(chan textReply, 1)
			go func() {
				_, reply := rpc.call(textMeasure, 100*time.Millisecond, func(*writer) {})
				result <- reply
			}()
			select {
			case <-entered:
			case <-time.After(time.Second):
				t.Fatal("the writer was not called")
			}
			select {
			case got := <-result:
				if !errors.Is(got.err, errTextTimeout) {
					t.Fatalf("text request returned %v", got.err)
				}
			case <-time.After(time.Second):
				t.Fatal("the text request exceeded its deadline")
			}
			if rpc.complete(1, textMeasure, textReply{}) {
				t.Fatal("a reply after the deadline was accepted")
			}
		})
	}
}

func TestTextRPCCommitBudgetCapsStackedSlowReplies(t *testing.T) {
	var writes atomic.Int32
	rpc := newTextRPC(func([]byte, time.Time) error {
		writes.Add(1)
		return nil // drop every reply to simulate a stalled Java pipe
	})
	defer rpc.close()
	rpc.setBudgets(30*time.Millisecond, 75*time.Millisecond, 5*time.Second, 5*time.Second)

	const totalCalls = 15
	start := time.Now()
	rpc.beginCommit()
	var timeouts, budgetExceeded int
	for range totalCalls {
		_, reply := rpc.call(textMeasure, 0, func(w *writer) { w.u32(1) })
		switch {
		case errors.Is(reply.err, errTextTimeout):
			timeouts++
		case errors.Is(reply.err, errTextBudgetExceeded):
			budgetExceeded++
		default:
			t.Fatalf("unexpected reply error: %v", reply.err)
		}
	}
	rpc.endCommit()
	elapsed := time.Since(start)

	// Without a per-commit budget, 15 calls x 30ms would take >= 450ms (and 15s at 1s).
	if elapsed > 200*time.Millisecond {
		t.Fatalf("commit waited %v, expected <= 200ms within 75ms budget", elapsed)
	}
	if timeouts == 0 || budgetExceeded == 0 || timeouts+budgetExceeded != totalCalls {
		t.Fatalf("timeouts=%d budgetExceeded=%d, want both >0 summing to %d", timeouts, budgetExceeded, totalCalls)
	}
	// Short-circuited calls must not even hit the pipe writer.
	if w := writes.Load(); w >= totalCalls {
		t.Fatalf("pipe writes = %d, expected short-circuiting well below %d", w, totalCalls)
	}
	st := rpc.stats()
	if st.Requests != totalCalls || st.Timeouts != uint64(timeouts) || st.BudgetExceeded != uint64(budgetExceeded) {
		t.Fatalf("stats mismatch: %+v (timeouts=%d budgetExceeded=%d)", st, timeouts, budgetExceeded)
	}
}

func TestTextRPCPermanentCloseShortCircuitsWithoutRecovery(t *testing.T) {
	t.Run("explicit_close", func(t *testing.T) {
		var recovered atomic.Int32
		rpc := newTextRPC(func([]byte, time.Time) error { return nil })
		rpc.setBudgets(50*time.Millisecond, 100*time.Millisecond, 10*time.Millisecond, 50*time.Millisecond)
		rpc.setRecovery(func() { recovered.Add(1) })
		rpc.close()
		rpc.close() // idempotent

		start := time.Now()
		rpc.beginCommit()
		for range 10 {
			_, reply := rpc.call(textPrepare, 0, func(*writer) {})
			if !errors.Is(reply.err, errTextClosed) {
				t.Fatalf("reply.err = %v, want errTextClosed", reply.err)
			}
		}
		rpc.endCommit()
		if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
			t.Fatalf("closed pipe calls took %v, expected immediate short-circuit", elapsed)
		}
		time.Sleep(30 * time.Millisecond)
		if recovered.Load() != 0 {
			t.Fatalf("recovery fired %d times on permanently closed pipe", recovered.Load())
		}
		if st := rpc.stats(); st.ClosedErrors != 10 {
			t.Fatalf("ClosedErrors = %d, want 10", st.ClosedErrors)
		}
	})

	t.Run("write_eof_marks_closed", func(t *testing.T) {
		var recovered atomic.Int32
		rpc := newTextRPC(func([]byte, time.Time) error { return io.ErrClosedPipe })
		rpc.setBudgets(100*time.Millisecond, 200*time.Millisecond, 10*time.Millisecond, 50*time.Millisecond)
		rpc.setRecovery(func() { recovered.Add(1) })
		defer rpc.close()

		_, reply := rpc.call(textMeasure, 0, func(*writer) {})
		if !errors.Is(reply.err, errTextClosed) {
			t.Fatalf("first reply.err = %v, want errTextClosed", reply.err)
		}
		if !rpc.isClosed() {
			t.Fatal("rpc did not mark itself closed after io.ErrClosedPipe")
		}
		start := time.Now()
		_, reply2 := rpc.call(textLayoutOp, 0, func(*writer) {})
		if !errors.Is(reply2.err, errTextClosed) {
			t.Fatalf("second reply.err = %v, want errTextClosed", reply2.err)
		}
		if time.Since(start) > 20*time.Millisecond {
			t.Fatal("second call after EOF did not short-circuit")
		}
		time.Sleep(30 * time.Millisecond)
		if recovered.Load() != 0 {
			t.Fatalf("recovery fired %d times after permanent EOF", recovered.Load())
		}
	})
}

func TestTextRPCRecoveryBackoffAndLateReplyAcceleration(t *testing.T) {
	t.Run("dropped_reply_backoff_and_clean_completion", func(t *testing.T) {
		var drop atomic.Bool
		drop.Store(true)
		var rpc *textRPC
		rpc = newTextRPC(func(payload []byte, _ time.Time) error {
			if drop.Load() {
				return nil
			}
			r := reader{payload}
			id := r.u64()
			kind := r.byte()
			rpc.complete(id, kind, textReply{inlineLen: 8})
			return nil
		})
		defer rpc.close()
		rpc.setBudgets(20*time.Millisecond, 40*time.Millisecond, 15*time.Millisecond, 60*time.Millisecond)

		recoveredCh := make(chan struct{}, 4)
		rpc.setRecovery(func() {
			recoveredCh <- struct{}{}
		})

		// Commit 1 drops reply -> falls back -> schedules recovery.
		rpc.beginCommit()
		_, r1 := rpc.call(textMeasure, 0, func(*writer) {})
		rpc.endCommit()
		if !errors.Is(r1.err, errTextTimeout) {
			t.Fatalf("commit 1 err = %v, want errTextTimeout", r1.err)
		}

		// First recovery fires after initial backoff.
		select {
		case <-recoveredCh:
		case <-time.After(time.Second):
			t.Fatal("backoff recovery did not fire after dropped reply")
		}

		// Recovery commit succeeds cleanly once replies resume.
		drop.Store(false)
		rpc.beginCommit()
		_, r2 := rpc.call(textMeasure, 0, func(*writer) {})
		rpc.endCommit()
		if r2.err != nil {
			t.Fatalf("recovery commit err = %v, want nil", r2.err)
		}
		st := rpc.stats()
		if st.RecoveriesScheduled != 1 || st.RecoveriesCompleted != 1 {
			t.Fatalf("recovery stats = %+v, want 1 scheduled and 1 completed", st)
		}
	})

	t.Run("late_reply_accelerates_long_backoff", func(t *testing.T) {
		sentID := make(chan uint64, 1)
		rpc := newTextRPC(func(payload []byte, _ time.Time) error {
			r := reader{payload}
			sentID <- r.u64()
			return nil
		})
		defer rpc.close()
		// Long timer backoff (5s) proves recovery came from late reply acceleration.
		rpc.setBudgets(20*time.Millisecond, 40*time.Millisecond, 5*time.Second, 10*time.Second)

		recoveredCh := make(chan struct{}, 4)
		rpc.setRecovery(func() {
			recoveredCh <- struct{}{}
		})

		rpc.beginCommit()
		_, r1 := rpc.call(textMeasure, 0, func(*writer) {})
		rpc.endCommit()
		if !errors.Is(r1.err, errTextTimeout) {
			t.Fatalf("commit 1 err = %v, want errTextTimeout", r1.err)
		}

		id := <-sentID
		// Deliver the late reply after timeout.
		if rpc.complete(id, textMeasure, textReply{inlineLen: 8}) {
			t.Fatal("late reply should not match expired call")
		}
		select {
		case <-recoveredCh:
		case <-time.After(500 * time.Millisecond):
			t.Fatal("late healthy reply did not accelerate recovery")
		}
		if st := rpc.stats(); st.LateReplies < 1 {
			t.Fatalf("LateReplies = %d, want >= 1", st.LateReplies)
		}
	})
}

func TestTextRPCBatchRoundTripAndPartialErrors(t *testing.T) {
	var writes atomic.Int32
	var rpc *textRPC
	rpc = newTextRPC(func(payload []byte, _ time.Time) error {
		writes.Add(1)
		r := reader{payload}
		id := r.u64()
		kind := r.byte()
		if kind != textBatch {
			t.Errorf("kind = %d, want textBatch (%d)", kind, textBatch)
			return nil
		}
		count := int(r.u32())
		var out writer
		out.u32(uint32(count))
		for i := range count {
			opKind := r.byte()
			opLen := int(r.u32())
			_ = r.buf[:opLen]
			r.buf = r.buf[opLen:]
			out.byte(opKind)
			if i == 1 {
				// Simulate isolated error on sub-op 1.
				out.byte(1)
				var errBuf writer
				errBuf.str("unknown prepared text 99")
				out.u32(uint32(len(errBuf.buf)))
				out.buf = append(out.buf, errBuf.buf...)
				continue
			}
			out.byte(0)
			if opKind == textMeasure {
				out.u32(8)
				var sz [8]byte
				binary.BigEndian.PutUint32(sz[0:], 0x42c80000) // 100
				binary.BigEndian.PutUint32(sz[4:], 0x41a00000) // 20
				out.buf = append(out.buf, sz[:]...)
			} else {
				out.u32(0)
			}
		}
		rpc.complete(id, kind, textReply{data: out.buf})
		return nil
	})
	defer rpc.close()

	ops := []textBatchOp{
		{kind: textPrepare, body: []byte{0, 0, 0, 1}},
		{kind: textMeasure, body: []byte{0, 0, 0, 99}},
		{kind: textMeasure, body: []byte{0, 0, 0, 1}},
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			_, replies, err := rpc.callBatch(0, ops)
			if err != nil {
				t.Errorf("callBatch: %v", err)
				return
			}
			if len(replies) != 3 {
				t.Errorf("len(replies) = %d, want 3", len(replies))
				return
			}
			if replies[0].err != nil {
				t.Errorf("op 0 err = %v", replies[0].err)
			}
			if !isUnknownPreparedTextError(replies[1].err) {
				t.Errorf("op 1 err = %v, want unknown prepared text", replies[1].err)
			}
			if replies[2].err != nil || len(replies[2].bytes()) != 8 {
				t.Errorf("op 2 = %+v, want 8-byte size", replies[2])
			}
		})
	}
	wg.Wait()
	if got := writes.Load(); got != 4 {
		t.Fatalf("pipe writes = %d, want 4 (1 per 3-op batch)", got)
	}
	st := rpc.stats()
	if st.BatchedRequests != 4 || st.BatchedOps != 12 {
		t.Fatalf("batch stats = %+v, want 4 requests / 12 ops", st)
	}
}

// A recovery lays out every surface's texts in commits of their own, and another commit can come before them. None is cut short while Java answers.
func TestTextRPCRecoveryCommitsOutlastTheBudget(t *testing.T) {
	var drop atomic.Bool
	drop.Store(true)
	var rpc *textRPC
	rpc = newTextRPC(func(payload []byte, _ time.Time) error {
		if !drop.Load() {
			r := reader{payload}
			id, kind := r.u64(), r.byte()
			time.AfterFunc(2*time.Millisecond, func() { rpc.complete(id, kind, textReply{inlineLen: 8}) })
		}
		return nil
	})
	defer rpc.close()
	rpc.setBudgets(20*time.Millisecond, 20*time.Millisecond, time.Millisecond, time.Millisecond)
	recovered := make(chan error, 1)
	rpc.setRecovery(func() {
		drop.Store(false)
		var err error
		for range 3 {
			rpc.beginCommit()
			for range 20 {
				_, reply := rpc.call(textMeasure, time.Second, func(*writer) {})
				err = errors.Join(err, reply.err)
			}
			rpc.endCommit()
		}
		recovered <- err
	})
	rpc.beginCommit()
	rpc.call(textMeasure, 0, func(*writer) {})
	rpc.endCommit()
	select {
	case err := <-recovered:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no recovery")
	}
}

func TestTextRPCRecoversAgainAfterALateReplyDuringRecovery(t *testing.T) {
	rpc := newTextRPC(func([]byte, time.Time) error { return nil })
	defer rpc.close()
	rpc.setBudgets(5*time.Millisecond, 100*time.Millisecond, time.Millisecond, 2*time.Millisecond)
	recoveries := make(chan struct{}, 8)
	var count atomic.Int32
	rpc.setRecovery(func() {
		if count.Add(1) == 1 {
			// As a canvas measures its text: outside a commit, which then finds nothing late of its own.
			rpc.call(textMeasure, 0, func(*writer) {})
			rpc.beginCommit()
			rpc.endCommit()
		}
		recoveries <- struct{}{}
	})
	rpc.beginCommit()
	rpc.call(textMeasure, 0, func(*writer) {})
	rpc.endCommit()
	for i := range 2 {
		select {
		case <-recoveries:
		case <-time.After(5 * time.Second):
			t.Fatalf("recovery %d never ran", i+1)
		}
	}
}
