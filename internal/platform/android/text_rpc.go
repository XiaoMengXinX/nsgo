package android

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// The outer text protocol messages carry an operation and an independent
// request ID. Prepared-text and layout IDs still name their native objects.
const (
	textPrepare byte = iota + 1
	textMeasure
	textLayoutOp
	textLines
	textCarets
	textBatch
)

const (
	// textTimeout caps any single text RPC round-trip, including its queued write.
	textTimeout = 200 * time.Millisecond
	// textCommitBudget caps total wall-clock time spent waiting on text RPCs
	// across one commit so stalled or dropped replies cannot compound into
	// multi-second engine freezes. During a recovery, which lays out every text
	// of the app again, it is charged only for requests Java did not answer in
	// time: an app with more text than fits would otherwise never finish.
	textCommitBudget = 300 * time.Millisecond

	// Recovery backoff bounds after transient text timeouts or budget exhaustion.
	textRecoveryInitialBackoff = 16 * time.Millisecond
	textRecoveryMaxBackoff     = 500 * time.Millisecond

	// maxTextBatchOps bounds the sub-operations carried in one TEXT_BATCH frame.
	maxTextBatchOps = 256
)

var (
	errTextTimeout        = errors.New("text request timed out")
	errTextBudgetExceeded = errors.New("text commit budget exceeded")
	errTextClosed         = errors.New("text pipe closed")
)

func isTransientTextError(err error) bool {
	return errors.Is(err, errTextTimeout) || errors.Is(err, errTextBudgetExceeded)
}

func isPermanentPipeError(err error) bool {
	return errors.Is(err, errTextClosed) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrClosedPipe) ||
		errors.Is(err, os.ErrClosed)
}

func textOperation(kind byte) string {
	switch kind {
	case textPrepare:
		return "prepare"
	case textMeasure:
		return "measure"
	case textLayoutOp:
		return "layout"
	case textLines:
		return "lines"
	case textCarets:
		return "carets"
	case textBatch:
		return "batch"
	default:
		return fmt.Sprintf("operation %d", kind)
	}
}

type textReply struct {
	data      []byte
	err       error
	inline    [16]byte
	inlineLen uint8
}

func (r *textReply) bytes() []byte {
	if r.data != nil {
		return r.data
	}
	return r.inline[:r.inlineLen]
}

// textBatchOp is one sub-operation encoded inside a TEXT_BATCH request.
type textBatchOp struct {
	kind byte
	body []byte
}

func encodeTextBatch(w *writer, ops []textBatchOp) {
	w.u32(uint32(len(ops)))
	for _, op := range ops {
		w.byte(op.kind)
		w.u32(uint32(len(op.body)))
		w.buf = append(w.buf, op.body...)
	}
}

func decodeTextBatchReply(data []byte, ops []textBatchOp) ([]textReply, error) {
	if len(data) < 4 {
		return nil, errors.New("truncated text batch reply")
	}
	r := reader{data}
	count := int(r.u32())
	if count != len(ops) {
		return nil, fmt.Errorf("text batch reply count %d, want %d", count, len(ops))
	}
	out := make([]textReply, count)
	for i := range count {
		if len(r.buf) < 6 {
			return nil, fmt.Errorf("truncated text batch sub-reply %d", i)
		}
		opKind := r.byte()
		failed := r.byte()
		bodyLen := int(r.u32())
		if bodyLen < 0 || bodyLen > len(r.buf) {
			return nil, fmt.Errorf("invalid text batch sub-reply %d length %d", i, bodyLen)
		}
		body := r.buf[:bodyLen]
		r.buf = r.buf[bodyLen:]
		if opKind != ops[i].kind {
			out[i] = textReply{err: fmt.Errorf("received a %s sub-reply for %s", textOperation(opKind), textOperation(ops[i].kind))}
			continue
		}
		if failed != 0 {
			if failed == 1 && len(body) >= 4 && uint32(len(body)-4) == binary.BigEndian.Uint32(body) {
				sub := reader{body}
				out[i] = textReply{err: errors.New(sub.str())}
			} else {
				out[i] = textReply{err: errors.New("malformed error reply")}
			}
			continue
		}
		if len(body) <= len(out[i].inline) {
			out[i].inlineLen = uint8(len(body))
			copy(out[i].inline[:], body)
		} else {
			out[i].data = slices.Clone(body)
		}
	}
	if len(r.buf) != 0 {
		return nil, fmt.Errorf("trailing bytes in text batch reply (%d)", len(r.buf))
	}
	return out, nil
}

// textRPCStats snapshots cumulative counters for observability and testing.
type textRPCStats struct {
	Requests            uint64
	BatchedRequests     uint64
	BatchedOps          uint64
	Successes           uint64
	Timeouts            uint64
	BudgetExceeded      uint64
	ClosedErrors        uint64
	RemoteErrors        uint64
	LateReplies         uint64
	RecoveriesScheduled uint64
	RecoveriesCompleted uint64
	TotalWaitNanos      int64
}

type textCall struct {
	kind     byte
	deadline time.Time
	reply    chan textReply
}

type textWork struct {
	id       uint64
	kind     byte
	buf      *[]byte
	deadline time.Time
}

// textRPC has one text writer per pipe. A write queued behind another message
// cannot keep the engine waiting past its deadline, neither a late nor a
// duplicate reply can fill another request's reply slot, total wait time within
// a commit is bounded by commitBudget, and transient timeouts schedule
// asynchronous recovery once Java responds again or after bounded backoff.
type textRPC struct {
	ids       atomic.Uint64
	mu        sync.Mutex
	pending   map[uint64]*textCall
	queue     chan textWork
	closed    chan struct{}
	closeOnce sync.Once
	closedFlg atomic.Bool
	bufPool   sync.Pool
	callPool  sync.Pool
	timerPool sync.Pool

	budgetMu           sync.Mutex
	perCallTimeout     time.Duration
	commitBudget       time.Duration
	recoveryInitial    time.Duration
	recoveryMax        time.Duration
	onRecover          func()
	inCommit           bool
	commitUsed         time.Duration
	commitExhausted    bool
	commitHadFallback  bool
	outsideWindowStart time.Time
	outsideFailUsed    time.Duration
	needsRecovery      bool
	recoveryRunning    bool
	recoveryLate       bool // a request was late since the recovery began
	recoveryScheduled  bool
	recoveryAttempts   int
	recoveryTimer      *time.Timer
	recoveryGeneration uint64

	statsRequests     atomic.Uint64
	statsBatchedReqs  atomic.Uint64
	statsBatchedOps   atomic.Uint64
	statsSuccesses    atomic.Uint64
	statsTimeouts     atomic.Uint64
	statsBudgetEx     atomic.Uint64
	statsClosedErrs   atomic.Uint64
	statsRemoteErrs   atomic.Uint64
	statsLateReplies  atomic.Uint64
	statsRecScheduled atomic.Uint64
	statsRecCompleted atomic.Uint64
	statsWaitNanos    atomic.Int64
}

func newTextRPC(write func([]byte, time.Time) error) *textRPC {
	rpc := &textRPC{
		pending:         map[uint64]*textCall{},
		queue:           make(chan textWork, 1),
		closed:          make(chan struct{}),
		perCallTimeout:  textTimeout,
		commitBudget:    textCommitBudget,
		recoveryInitial: textRecoveryInitialBackoff,
		recoveryMax:     textRecoveryMaxBackoff,
	}
	rpc.bufPool.New = func() any {
		b := make([]byte, 0, 256)
		return &b
	}
	rpc.callPool.New = func() any {
		return &textCall{reply: make(chan textReply, 1)}
	}
	go rpc.write(write)
	return rpc
}

func (rpc *textRPC) setRecovery(fn func()) {
	rpc.budgetMu.Lock()
	rpc.onRecover = fn
	rpc.budgetMu.Unlock()
}

func (rpc *textRPC) setBudgets(perCall, commit, initialBackoff, maxBackoff time.Duration) {
	rpc.budgetMu.Lock()
	if perCall > 0 {
		rpc.perCallTimeout = perCall
	}
	if commit > 0 {
		rpc.commitBudget = commit
	}
	if initialBackoff > 0 {
		rpc.recoveryInitial = initialBackoff
	}
	if maxBackoff > 0 {
		rpc.recoveryMax = maxBackoff
	}
	rpc.budgetMu.Unlock()
}

func (rpc *textRPC) isClosed() bool {
	return rpc.closedFlg.Load()
}

func (rpc *textRPC) isBudgetExhausted() bool {
	rpc.budgetMu.Lock()
	defer rpc.budgetMu.Unlock()
	if rpc.inCommit {
		return rpc.commitExhausted || rpc.commitUsed >= rpc.commitBudget
	}
	if !rpc.outsideWindowStart.IsZero() && time.Since(rpc.outsideWindowStart) < rpc.commitBudget {
		return rpc.outsideFailUsed >= rpc.commitBudget
	}
	return false
}

// beginCommit resets the per-commit text RPC time budget at the start of a commit pass.
func (rpc *textRPC) beginCommit() {
	rpc.budgetMu.Lock()
	rpc.inCommit = true
	rpc.commitUsed = 0
	rpc.commitExhausted = false
	rpc.commitHadFallback = false
	rpc.budgetMu.Unlock()
}

// endCommit closes the active commit budget window and arms bounded-backoff
// recovery if any text RPC fell back transiently during the commit.
func (rpc *textRPC) endCommit() {
	rpc.budgetMu.Lock()
	hadFallback := rpc.commitHadFallback
	rpc.inCommit = false
	rpc.commitUsed = 0
	rpc.commitExhausted = false
	rpc.commitHadFallback = false
	if hadFallback && !rpc.isClosed() {
		rpc.needRecoveryLocked()
	}
	rpc.budgetMu.Unlock()
}

func (rpc *textRPC) stats() textRPCStats {
	return textRPCStats{
		Requests:            rpc.statsRequests.Load(),
		BatchedRequests:     rpc.statsBatchedReqs.Load(),
		BatchedOps:          rpc.statsBatchedOps.Load(),
		Successes:           rpc.statsSuccesses.Load(),
		Timeouts:            rpc.statsTimeouts.Load(),
		BudgetExceeded:      rpc.statsBudgetEx.Load(),
		ClosedErrors:        rpc.statsClosedErrs.Load(),
		RemoteErrors:        rpc.statsRemoteErrs.Load(),
		LateReplies:         rpc.statsLateReplies.Load(),
		RecoveriesScheduled: rpc.statsRecScheduled.Load(),
		RecoveriesCompleted: rpc.statsRecCompleted.Load(),
		TotalWaitNanos:      rpc.statsWaitNanos.Load(),
	}
}

func (rpc *textRPC) stopRecoveryTimerLocked() {
	if rpc.recoveryTimer != nil {
		rpc.recoveryTimer.Stop()
		rpc.recoveryTimer = nil
	}
	rpc.recoveryScheduled = false
	rpc.recoveryGeneration++
}

func (rpc *textRPC) scheduleRecoveryLocked() {
	if rpc.isClosed() || rpc.recoveryScheduled || rpc.recoveryRunning || rpc.onRecover == nil {
		return
	}
	delay := rpc.recoveryInitial
	if delay <= 0 {
		delay = textRecoveryInitialBackoff
	}
	maxDelay := max(rpc.recoveryMax, delay)
	for range min(rpc.recoveryAttempts, 10) {
		delay *= 2
		if delay >= maxDelay {
			delay = maxDelay
			break
		}
	}
	rpc.recoveryAttempts++
	rpc.recoveryScheduled = true
	rpc.recoveryGeneration++
	gen := rpc.recoveryGeneration
	rpc.recoveryTimer = time.AfterFunc(delay, func() {
		rpc.fireRecovery(gen)
	})
}

func (rpc *textRPC) fireRecovery(gen uint64) {
	rpc.budgetMu.Lock()
	if rpc.isClosed() || !rpc.recoveryScheduled || rpc.recoveryGeneration != gen {
		rpc.budgetMu.Unlock()
		return
	}
	if rpc.inCommit {
		// Defer until the active commit finishes so recovery never collides with it.
		rpc.recoveryTimer = nil
		rpc.recoveryScheduled = false
		delay := rpc.recoveryInitial
		if delay <= 0 {
			delay = textRecoveryInitialBackoff
		}
		rpc.recoveryScheduled = true
		rpc.recoveryGeneration++
		nextGen := rpc.recoveryGeneration
		rpc.recoveryTimer = time.AfterFunc(delay, func() {
			rpc.fireRecovery(nextGen)
		})
		rpc.budgetMu.Unlock()
		return
	}
	rpc.recoveryScheduled = false
	rpc.recoveryTimer = nil
	rpc.recoveryRunning, rpc.recoveryLate = true, false
	cb := rpc.onRecover
	rpc.budgetMu.Unlock()
	rpc.recover(cb)
}

// needRecoveryLocked has every text laid out again after a late request, once
// a running recovery ends.
func (rpc *textRPC) needRecoveryLocked() {
	rpc.needsRecovery = true
	if rpc.recoveryRunning {
		rpc.recoveryLate = true
		return
	}
	rpc.scheduleRecoveryLocked()
}

// recover runs fn, which returns once every surface has laid out its texts, and
// ends the recovery.
func (rpc *textRPC) recover(fn func()) {
	rpc.statsRecScheduled.Add(1)
	fn()
	rpc.budgetMu.Lock()
	defer rpc.budgetMu.Unlock()
	rpc.recoveryRunning = false
	if rpc.isClosed() {
		return
	}
	if rpc.recoveryLate {
		rpc.scheduleRecoveryLocked()
		return
	}
	rpc.needsRecovery = false
	rpc.recoveryAttempts = 0
	rpc.statsRecCompleted.Add(1)
}

// onHealthyReply accelerates a pending backoff timer when Java proves alive
// again by delivering a non-error reply on the pipe.
func (rpc *textRPC) onHealthyReply() {
	rpc.budgetMu.Lock()
	// The late reply of a text that is late every time would leave no backoff.
	if rpc.recoveryAttempts > 1 ||
		rpc.isClosed() || !rpc.needsRecovery || !rpc.recoveryScheduled || rpc.inCommit || rpc.recoveryRunning || rpc.onRecover == nil {
		rpc.budgetMu.Unlock()
		return
	}
	rpc.stopRecoveryTimerLocked()
	rpc.recoveryRunning, rpc.recoveryLate = true, false
	cb := rpc.onRecover
	rpc.budgetMu.Unlock()
	go rpc.recover(cb)
}

func (rpc *textRPC) reserveTimeout(requested time.Duration) (effective time.Duration, fromBudgetCap bool, err error) {
	if rpc.isClosed() {
		return 0, false, errTextClosed
	}
	rpc.budgetMu.Lock()
	defer rpc.budgetMu.Unlock()
	capTimeout := requested
	if capTimeout <= 0 {
		capTimeout = rpc.perCallTimeout
	}
	if rpc.inCommit {
		if rpc.commitExhausted || rpc.commitUsed >= rpc.commitBudget {
			rpc.commitExhausted = true
			rpc.commitHadFallback = true
			rpc.needsRecovery = true
			return 0, true, errTextBudgetExceeded
		}
		rem := rpc.commitBudget - rpc.commitUsed
		if rem < capTimeout {
			return rem, true, nil
		}
		return capTimeout, false, nil
	}
	if !rpc.outsideWindowStart.IsZero() {
		if time.Since(rpc.outsideWindowStart) >= rpc.commitBudget {
			rpc.outsideWindowStart = time.Time{}
			rpc.outsideFailUsed = 0
		} else if rpc.outsideFailUsed >= rpc.commitBudget {
			rpc.needRecoveryLocked()
			return 0, true, errTextBudgetExceeded
		} else if rem := rpc.commitBudget - rpc.outsideFailUsed; rem < capTimeout {
			return rem, true, nil
		}
	}
	return capTimeout, false, nil
}

func (rpc *textRPC) finishCall(elapsed time.Duration, err error) {
	rpc.statsWaitNanos.Add(int64(elapsed))
	rpc.budgetMu.Lock()
	if rpc.inCommit && (err != nil || !rpc.recoveryRunning) {
		rpc.commitUsed += elapsed
		if rpc.commitUsed >= rpc.commitBudget {
			rpc.commitExhausted = true
		}
	}
	switch {
	case err == nil:
		rpc.outsideWindowStart = time.Time{}
		rpc.outsideFailUsed = 0
	case errors.Is(err, errTextClosed):
		// Permanent pipe close: do not schedule recovery.
		rpc.stopRecoveryTimerLocked()
		rpc.needsRecovery = false
		rpc.recoveryRunning = false
	case isTransientTextError(err):
		if rpc.inCommit {
			rpc.commitHadFallback = true
			rpc.needsRecovery = true
		} else {
			if rpc.outsideWindowStart.IsZero() {
				rpc.outsideWindowStart = time.Now()
			}
			rpc.outsideFailUsed += elapsed
			rpc.needRecoveryLocked()
		}
	}
	rpc.budgetMu.Unlock()
}

func (rpc *textRPC) putBuf(bp *[]byte) {
	if cap(*bp) <= 64<<10 {
		*bp = (*bp)[:0]
		rpc.bufPool.Put(bp)
	}
}

func (rpc *textRPC) write(write func([]byte, time.Time) error) {
	for {
		select {
		case <-rpc.closed:
			return
		case work := <-rpc.queue:
			if time.Now().Before(work.deadline) {
				if err := write(*work.buf, work.deadline); err != nil {
					if isPermanentPipeError(err) {
						rpc.close()
						rpc.complete(work.id, work.kind, textReply{err: errTextClosed})
					} else {
						rpc.complete(work.id, work.kind, textReply{err: err})
					}
				}
			}
			rpc.putBuf(work.buf)
		}
	}
}

func (rpc *textRPC) call(kind byte, timeout time.Duration, body func(*writer)) (uint64, textReply) {
	rpc.statsRequests.Add(1)
	id := rpc.ids.Add(1)
	effective, fromBudgetCap, reserveErr := rpc.reserveTimeout(timeout)
	if reserveErr != nil {
		if errors.Is(reserveErr, errTextClosed) {
			rpc.statsClosedErrs.Add(1)
		} else {
			rpc.statsBudgetEx.Add(1)
		}
		return id, textReply{err: reserveErr}
	}

	start := time.Now()
	bp := rpc.bufPool.Get().(*[]byte)
	w := writer{(*bp)[:0]}
	w.u64(id)
	w.byte(kind)
	body(&w)
	*bp = w.buf
	deadline := start.Add(effective)
	call := rpc.callPool.Get().(*textCall)
	call.kind = kind
	call.deadline = deadline
	rpc.mu.Lock()
	rpc.pending[id] = call
	rpc.mu.Unlock()
	var timer *time.Timer
	if v := rpc.timerPool.Get(); v != nil {
		timer = v.(*time.Timer)
		timer.Reset(effective)
	} else {
		timer = time.NewTimer(effective)
	}
	completed := false
	defer func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		rpc.timerPool.Put(timer)
		if !completed {
			rpc.mu.Lock()
			delete(rpc.pending, id)
			rpc.mu.Unlock()
		}
	}()
	timeoutErr := func() error {
		if fromBudgetCap {
			rpc.statsBudgetEx.Add(1)
			return errTextBudgetExceeded
		}
		rpc.statsTimeouts.Add(1)
		return errTextTimeout
	}
	work := textWork{id: id, kind: kind, buf: bp, deadline: deadline}
	select {
	case <-rpc.closed:
		rpc.putBuf(bp)
		rpc.statsClosedErrs.Add(1)
		rpc.finishCall(time.Since(start), errTextClosed)
		return id, textReply{err: errTextClosed}
	case <-timer.C:
		rpc.putBuf(bp)
		err := timeoutErr()
		rpc.finishCall(time.Since(start), err)
		return id, textReply{err: err}
	case rpc.queue <- work:
	}
	select {
	case <-rpc.closed:
		rpc.statsClosedErrs.Add(1)
		rpc.finishCall(time.Since(start), errTextClosed)
		return id, textReply{err: errTextClosed}
	case <-timer.C:
		err := timeoutErr()
		rpc.finishCall(time.Since(start), err)
		return id, textReply{err: err}
	case reply := <-call.reply:
		completed = true
		// complete() already removed id from pending before sending on call.reply,
		// and rpc.write never holds a pointer to call, so call is exclusively owned here.
		rpc.callPool.Put(call)
		switch {
		case reply.err == nil:
			rpc.statsSuccesses.Add(1)
		case errors.Is(reply.err, errTextClosed):
			rpc.statsClosedErrs.Add(1)
		case errors.Is(reply.err, errTextTimeout):
			rpc.statsTimeouts.Add(1)
		case errors.Is(reply.err, errTextBudgetExceeded):
			rpc.statsBudgetEx.Add(1)
		default:
			rpc.statsRemoteErrs.Add(1)
		}
		rpc.finishCall(time.Since(start), reply.err)
		return id, reply
	}
}

// callBatch sends ops in one TEXT_BATCH pipe round-trip and decodes the matching sub-replies.
func (rpc *textRPC) callBatch(timeout time.Duration, ops []textBatchOp) (uint64, []textReply, error) {
	if len(ops) == 0 {
		return 0, nil, nil
	}
	if len(ops) > maxTextBatchOps {
		return 0, nil, fmt.Errorf("text batch too large: %d ops (max %d)", len(ops), maxTextBatchOps)
	}
	rpc.statsBatchedReqs.Add(1)
	rpc.statsBatchedOps.Add(uint64(len(ops)))
	id, reply := rpc.call(textBatch, timeout, func(w *writer) {
		encodeTextBatch(w, ops)
	})
	if reply.err != nil {
		return id, nil, reply.err
	}
	sub, err := decodeTextBatchReply(reply.bytes(), ops)
	if err != nil {
		return id, nil, err
	}
	return id, sub, nil
}

// complete claims an exact pending request once. The pipe reader never
// waits for the engine goroutine to take a reply.
func (rpc *textRPC) complete(id uint64, kind byte, reply textReply) bool {
	rpc.mu.Lock()
	call, ok := rpc.pending[id]
	ok = ok && time.Now().Before(call.deadline)
	if ok {
		delete(rpc.pending, id)
	}
	rpc.mu.Unlock()
	if !ok {
		rpc.statsLateReplies.Add(1)
		if reply.err == nil {
			rpc.onHealthyReply()
		}
		return false
	}
	if kind != call.kind {
		reply = textReply{err: fmt.Errorf("received a %s reply for %s", textOperation(kind), textOperation(call.kind))}
	}
	call.reply <- reply
	if reply.err == nil {
		rpc.onHealthyReply()
	}
	return true
}

func (rpc *textRPC) close() {
	rpc.closeOnce.Do(func() {
		rpc.closedFlg.Store(true)
		close(rpc.closed)
		rpc.budgetMu.Lock()
		rpc.stopRecoveryTimerLocked()
		rpc.needsRecovery = false
		rpc.recoveryRunning = false
		rpc.budgetMu.Unlock()
	})
}
