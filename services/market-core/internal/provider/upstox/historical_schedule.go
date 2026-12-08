package upstox

import (
	"context"
	"errors"
	"time"
)

// NextDailyRepair is deliberately outside the Indian derivatives close
// window. Startup repair remains responsible for recovery after downtime.
func NextDailyRepair(now time.Time) time.Time {
	ist := time.FixedZone("IST", 19800)
	local := now.In(ist)
	next := time.Date(local.Year(), local.Month(), local.Day(), 17, 15, 0, 0, ist)
	if !next.After(local) {
		next = next.AddDate(0, 0, 1)
	}
	for next.Weekday() == time.Saturday || next.Weekday() == time.Sunday {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// RunDailyRepair shares the existing repairer's concurrency gate and volume
// reconciliation. It never retries continuously or requests synthetic/5s
// history from Upstox. One bounded attempt per weekday, plus startup repair.
func (r *HistoricalRepairer) RunDailyRepair(ctx context.Context, onError func(error)) {
	for ctx.Err() == nil {
		timer := time.NewTimer(time.Until(NextDailyRepair(time.Now())))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		_, err := r.Repair(runCtx, HistoricalRepairRequest{
			Days: 3, Reason: "scheduled_intraday_reconciliation", IntradayOnly: true,
		})
		cancel()
		if err != nil && !errors.Is(err, context.Canceled) && onError != nil {
			onError(err)
		}
	}
}
