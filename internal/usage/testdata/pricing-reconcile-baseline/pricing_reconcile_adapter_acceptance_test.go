//go:build agentdeck_acceptance

package usage

import (
	"context"
	"time"
)

func reconcileAdapt(ctx context.Context, service *Service, from, to time.Time) (reconcileExport, error) {
	at := service.now()
	header := reconcileHeader{Adapter: "baseline", From: from, To: to, At: at}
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
		for column := rcResolutionState; column < rcColumnCount; column++ {
			row[column] = "n/a"
		}
		export.Rows = append(export.Rows, row)
		return nil
	})
	if err != nil {
		return reconcileExport{}, err
	}
	return export.finish()
}
