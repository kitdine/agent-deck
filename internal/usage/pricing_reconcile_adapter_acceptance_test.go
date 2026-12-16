//go:build agentdeck_acceptance

package usage

import (
	"context"
	"strconv"
	"time"
)

func reconcileAdapt(ctx context.Context, service *Service, from, to time.Time) (reconcileExport, error) {
	at := service.now()
	header := reconcileHeader{Adapter: "candidate", From: from, To: to, At: at}
	if err := header.validateWindow(); err != nil {
		return reconcileExport{}, err
	}
	read, err := service.openPricingRead(ctx, at)
	if err != nil {
		return reconcileExport{}, err
	}
	defer read.tx.Rollback()
	header.KnowledgeCutoff, header.RuleSet = read.rules.cutoff, read.rules.digest
	export := reconcileExport{Header: header}
	err = read.visit(ctx, InvocationPricingFilter{From: from, To: to}, func(event storedEvent, at time.Time) error {
		route, priced, err := read.priceDetailed(event, at)
		if err != nil {
			return err
		}
		row, err := reconcileSharedRow(event, at, route, priced)
		if err != nil {
			return err
		}
		if resolution := priced.ModelResolution; resolution != nil {
			row[rcResolutionState] = resolution.State
			row[rcResolutionEvidence] = resolution.EvidenceClass
			row[rcResolvedModel] = resolution.ResolvedModel
			row[rcRateMissing] = strconv.FormatBool(resolution.RateMissing)
			row[rcUnprovenDetail] = resolution.UnprovenDetail
			row[rcProvenEndpoint] = resolution.Route.Endpoint
			row[rcProvenChannel] = resolution.Route.Channel
		}
		export.Rows = append(export.Rows, row)
		return nil
	})
	if err != nil {
		return reconcileExport{}, err
	}
	return export.finish()
}
