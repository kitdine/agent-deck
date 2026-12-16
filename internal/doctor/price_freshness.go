package doctor

import (
	"time"

	"github.com/kitdine/agent-deck/internal/usage"
)

// PriceFreshnessCheck projects facts about a present, recognizable catalog.
// Persist the inputs as well as the verdict so the desktop can rejudge the row.
func PriceFreshnessCheck(in usage.PriceFreshnessInputs, now time.Time) Check {
	judgement := usage.JudgeFreshness(now, in)
	check := Check{
		Name: "price_freshness", Status: "ok", Count: judgement.AgeDays,
		AgeBasis: in.AgeBasis, LastUpdateOutcome: in.LastUpdateOutcome,
	}
	if !in.BasisAt.IsZero() {
		check.BasisAt = in.BasisAt.UTC().Format(time.RFC3339Nano)
	}
	if !in.LastUpdateAt.IsZero() {
		check.LastUpdateAt = in.LastUpdateAt.UTC().Format(time.RFC3339Nano)
	}
	if judgement.FailureShown {
		check.Reason = "price_update_failed"
	}
	switch judgement.State {
	case usage.FreshnessUnknown:
		check.Status = "warning"
		check.Code = "price_catalog_age_unknown"
		if judgement.UnknownReason == usage.FreshnessUnknownTimeInFuture {
			check.Reason = "price_catalog_time_in_future"
		} else {
			check.Reason = "price_catalog_time_missing"
		}
	case usage.FreshnessStale:
		check.Status = "warning"
		check.Code = "price_catalog_stale"
		if !judgement.FailureShown {
			if in.AgeBasis == usage.FreshnessBasisContentLowerBound {
				check.Reason = "price_catalog_unconfirmed"
			} else {
				check.Reason = "price_catalog_stale"
			}
		}
	}
	if check.Reason != "" {
		check.Resource = "price_catalog"
		check.ActionKind = "update_prices"
		check.Recovery = "agentdeck price update"
	}
	return check
}
