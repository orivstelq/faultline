package execute

import (
	"context"
	"slices"
	"sync"
	"time"
)

type observation struct {
	mu            sync.Mutex
	start         time.Time
	result        *Result
	firstDispatch time.Duration
	batchStarts   int
	dispatched    int
	finished      int
	failure       string
}

func dispatch(parent, runCtx context.Context, start time.Time, result *Result, send func(context.Context, PlanEntry) (Response, string)) {
	result.Deliveries = make([]Delivery, len(result.Plan.Entries))
	observed := observation{start: start, result: result}
	delay := result.Plan.InitialDelay
	for batch := range slices.Chunk(result.Plan.Entries, result.Plan.Concurrency) {
		if !wait(runCtx, delay) {
			break
		}
		observed.batchStarts = 0
		batchCtx, cancel := context.WithCancel(runCtx)
		runBatch(batch, func(entry PlanEntry, releaseTime time.Time) {
			if !wait(batchCtx, time.Until(releaseTime.Add(entry.Delay))) {
				return
			}
			delivery, ok := observed.begin(batchCtx, entry.Sequence)
			if ok {
				delivery.Response, delivery.Error = send(batchCtx, entry)
				observed.finish(parent, runCtx, delivery, cancel)
			}
		})
		cancel()
		if observed.failure != "" || runCtx.Err() != nil {
			break
		}
		delay = result.Plan.BetweenBatches
	}

	deliveries := result.Deliveries[:0]
	for _, delivery := range result.Deliveries {
		if delivery.DispatchOrder != 0 {
			deliveries = append(deliveries, delivery)
		}
	}
	result.Deliveries = deliveries
	switch {
	case parent.Err() == context.Canceled:
		result.Outcome, result.Reason = Canceled, "canceled"
	case observed.failure != "":
		result.Outcome, result.Reason = Failed, observed.failure
	case runCtx.Err() != nil:
		result.Outcome, result.Reason = stopped(parent)
	case len(deliveries) != len(result.Plan.Entries) && deadlineReached(runCtx, time.Now()):
		result.Outcome, result.Reason = stopped(parent)
	case len(deliveries) != len(result.Plan.Entries):
		result.Outcome, result.Reason = Incomplete, "delivery_incomplete"
	default:
		result.Outcome = Completed
	}
}

// runBatch prepares all workers before releasing them against one time origin.
func runBatch(batch []PlanEntry, work func(PlanEntry, time.Time)) {
	if len(batch) == 1 {
		work(batch[0], time.Now())
		return
	}

	var ready, finished sync.WaitGroup
	ready.Add(len(batch))
	finished.Add(len(batch))
	release := make(chan struct{})
	var releaseTime time.Time
	for _, entry := range batch {
		go func() {
			defer finished.Done()
			ready.Done()
			<-release
			work(entry, releaseTime)
		}()
	}
	ready.Wait()
	releaseTime = time.Now()
	close(release)
	finished.Wait()
}

func deadlineReached(ctx context.Context, now time.Time) bool {
	deadline, ok := ctx.Deadline()
	return ok && !now.Before(deadline)
}

func (o *observation) begin(ctx context.Context, sequence int) (Delivery, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	// Timer delivery can lag the deadline when the process is descheduled.
	now := time.Now()
	if ctx.Err() != nil || deadlineReached(ctx, now) || o.failure != "" {
		return Delivery{}, false
	}
	elapsed := now.Sub(o.start)
	if o.batchStarts == 0 {
		o.firstDispatch = elapsed
	}
	o.batchStarts++
	o.dispatched++
	o.result.PeakInFlight = max(o.result.PeakInFlight, o.dispatched-o.finished)
	o.result.MaxBatchDispatchSpread = max(o.result.MaxBatchDispatchSpread, elapsed-o.firstDispatch)
	return Delivery{Sequence: sequence, DispatchOrder: o.dispatched, Elapsed: elapsed}, true
}

func (o *observation) finish(parent, runCtx context.Context, delivery Delivery, cancelBatch context.CancelFunc) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.finished++
	delivery.CompletionOrder = o.finished
	delivery.CompletionOffset = time.Since(o.start)
	delivery.Duration = delivery.CompletionOffset - delivery.Elapsed
	if delivery.Error != "" {
		if runCtx.Err() != nil {
			_, delivery.Error = stopped(parent)
		} else if o.failure == "" {
			o.failure = delivery.Error
			cancelBatch()
		}
	}
	o.result.Deliveries[delivery.Sequence-1] = delivery
}
