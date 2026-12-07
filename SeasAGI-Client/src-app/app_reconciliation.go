package main

import (
	"fmt"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/reconciliation"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

// ReconcileRequest holds the local bill reconciliation parameters submitted by the frontend.
type ReconcileRequest struct {
	CSV                string                       `json:"csv"`
	AmountToleranceUSD float64                      `json:"amount_tolerance_usd"`
	RatioTolerance     float64                      `json:"ratio_tolerance"`
	DateFrom           string                       `json:"date_from"`
	DateTo             string                       `json:"date_to"`
	Mapping            reconciliation.ColumnMapping `json:"mapping"`
}

// ReconcileProviderBill imports a provider bill CSV and reconciles it against local usage (P0-1).
// It reads only local usage records and uploads no bill or prompt content.
func (a *App) ReconcileProviderBill(req ReconcileRequest) (*reconciliation.Report, error) {
	if strings.TrimSpace(req.CSV) == "" {
		return nil, fmt.Errorf("csv is empty")
	}
	rows, err := reconciliation.ParseCSV(req.CSV, req.Mapping)
	if err != nil {
		return nil, err
	}
	rule := reconciliation.Rule{
		AmountToleranceMicro: usage.USDToMicro(req.AmountToleranceUSD),
		RatioTolerance:       req.RatioTolerance,
		DateFrom:             strings.TrimSpace(req.DateFrom),
		DateTo:               strings.TrimSpace(req.DateTo),
	}
	report := reconciliation.Reconcile(rows, a.usageSvc.GetAllRecords(), rule)
	return &report, nil
}
