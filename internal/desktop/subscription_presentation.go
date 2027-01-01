package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/kitdine/agent-deck/internal/quota"
	"github.com/kitdine/agent-deck/internal/store"
)

const subscriptionPresentationVersion = 1

var (
	ErrSubscriptionUnread         = errors.New("subscription section could not be read")
	ErrSubscriptionRootUnverified = errors.New("subscription state root could not be verified")
)

// SubscriptionPresentation carries the quota figures a desktop reader may
// show. A reader that does not know this key also does not know how a figure
// is withdrawn, so the v1 slots beside it stay empty while reading is on.
//
// Root is the physical state directory the read was tied to; null means it
// could not be verified, which is not evidence of a different root. The
// section can be unavailable under a verified root. Transaction is the read
// transaction's own version and is present even when Projection is withheld,
// so a proven withdrawal never depends on the ordering key.
type SubscriptionPresentation struct {
	FormatVersion   int                      `json:"format_version"`
	Root            *string                  `json:"root"`
	RequestID       *string                  `json:"request_id"`
	Transaction     *SubscriptionTransaction `json:"transaction"`
	Projection      *SubscriptionProjection  `json:"projection"`
	Available       bool                     `json:"available"`
	Reading         bool                     `json:"reading"`
	SelectedClients *[]quota.Client          `json:"selected_clients,omitempty"`
	Clients         []SubscriptionClient     `json:"clients"`
}

type SubscriptionTransaction struct {
	CoreEpoch int64   `json:"core_epoch"`
	Revision  int64   `json:"revision"`
	Boot      *string `json:"boot"`
	Mono      *int64  `json:"mono"`
}

type SubscriptionDeliveryKind string

const (
	DeliverySnapshot   SubscriptionDeliveryKind = "snapshot"
	DeliveryWithdrawal SubscriptionDeliveryKind = "withdrawal"
)

// SubscriptionDelivery says what one client's record is. A withdrawal is a
// proven reason to stop showing the client's earlier figures. Permanent marks
// an invalidated generation or sequence that may never be shown again; the
// other withdrawals are pauses that end with their cause.
type SubscriptionDelivery struct {
	Kind            SubscriptionDeliveryKind `json:"kind"`
	Reason          *string                  `json:"reason"`
	Permanent       bool                     `json:"permanent"`
	Generation      quota.Generation         `json:"generation"`
	Sequence        quota.CycleSeq           `json:"sequence"`
	RejectedThrough *quota.CycleSeq          `json:"rejected_through"`
	Comparison      *string                  `json:"comparison"`
	FailureAt       *string                  `json:"failure_at"`
	Partial         bool                     `json:"partial"`
}

// SubscriptionWindowDisplay holds the facts a surface needs to label one
// window. Without a plan the window is never expired, whatever its age.
type SubscriptionWindowDisplay struct {
	Attributed               bool    `json:"attributed"`
	LastReading              bool    `json:"last_reading"`
	Expired                  bool    `json:"expired"`
	PreviousPeriod           bool    `json:"previous_period"`
	ExpectedUpdateAt         *string `json:"expected_update_at"`
	EffectiveIntervalSeconds *int64  `json:"effective_interval_seconds"`
}

// DesktopSubscription is the one builder behind the full snapshot, the
// serving overlay and the read-only quota helper. root must have been opened
// before core. The returned section is always deliverable; the error only says
// why it carries no figures.
func (s Service) DesktopSubscription(ctx context.Context, root *quota.ReadRoot, core *store.Store, requestID string) (SubscriptionSnapshot, error) {
	section, err := unavailableSubscription(), ErrSubscriptionUnread
	if core != nil {
		section, err = s.BuildSubscription(ctx, core, time.Time{})
	}
	id, verified := root.Verify()
	if !verified {
		section, err = unavailableSubscription(), ErrSubscriptionRootUnverified
	}
	out := SubscriptionPresentation{
		FormatVersion: subscriptionPresentationVersion, Root: optional(id), RequestID: optional(requestID),
		Transaction: section.transaction, Projection: section.Projection, Available: section.Available,
		Reading: section.Reading, SelectedClients: section.SelectedClients, Clients: []SubscriptionClient{},
	}
	for _, client := range section.Clients {
		if section.Reading && client.Presentation == nil {
			// A core older than the identity schema has no generation to
			// withdraw these figures by.
			out.Available, out.Projection, out.Clients = false, nil, []SubscriptionClient{}
			err = ErrSubscriptionUnread
			break
		}
		if tx, facts := out.Transaction, client.Presentation; out.Projection == nil && tx != nil &&
			tx.Boot != nil && tx.Mono != nil && client.Client == string(quota.ClientAntigravity) &&
			facts != nil && facts.Withdrawn && facts.Invalidation == quota.InvalidatedIdentityKeyReset &&
			facts.KeyState != quota.KeyReplaced && client.QuotaContext != nil {
			// This transaction contains the writer's withdrawal. The
			// live route or a peer's unreadable settings can withhold an
			// ordinary projection, but they do not change this receipt.
			out.Projection = &SubscriptionProjection{tx.CoreEpoch, tx.Revision, *tx.Boot, *tx.Mono}
		}
		out.Clients = append(out.Clients, deliverSubscriptionClient(client))
	}
	if section.Reading {
		section = unavailableSubscription()
	}
	section.transaction, section.Presentation = nil, &out
	return section, err
}

func deliverSubscriptionClient(client SubscriptionClient) SubscriptionClient {
	facts := client.Presentation
	if facts == nil {
		client.Delivery = &SubscriptionDelivery{Kind: DeliveryWithdrawal, Reason: reasonText(quota.ReasonProbeDisabled)}
		return client
	}
	out := &SubscriptionDelivery{
		Kind: DeliverySnapshot, Generation: facts.Generation, Sequence: facts.Sequence,
		Comparison: optional(string(facts.Comparison)), Partial: facts.Partial,
	}
	if facts.HasRejection {
		out.RejectedThrough = &facts.RejectedThrough
	}
	if facts.Failed {
		out.FailureAt = timeText(facts.FailureAt)
	}
	switch {
	case facts.Withdrawn:
		out.Kind, out.Permanent, out.Reason = DeliveryWithdrawal, true, optional(string(facts.Invalidation))
	case facts.Paused:
		out.Kind, out.Reason = DeliveryWithdrawal, client.ApplicableReason
	default:
		windows := make([]SubscriptionWindow, len(client.Windows))
		for i, window := range client.Windows {
			row := facts.Windows[i]
			display := &SubscriptionWindowDisplay{
				Attributed: row.Confirmed, LastReading: row.Retained, Expired: row.Expired, PreviousPeriod: row.PreviousPeriod,
			}
			if seconds := int64(row.Interval / time.Second); seconds > 0 && !row.ExpectedUpdateAt.IsZero() {
				display.ExpectedUpdateAt, display.EffectiveIntervalSeconds = timeText(row.ExpectedUpdateAt), &seconds
			}
			window.Display = display
			windows[i] = window
		}
		client.Windows = windows
	}
	client.Delivery = out
	return client
}
