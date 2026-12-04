package main

import (
	"fmt"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/reconciliation"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

// ReconcileRequest 是前端提交的本地账单对账参数。
type ReconcileRequest struct {
	CSV                string                       `json:"csv"`
	AmountToleranceUSD float64                      `json:"amount_tolerance_usd"`
	RatioTolerance     float64                      `json:"ratio_tolerance"`
	DateFrom           string                       `json:"date_from"`
	DateTo             string                       `json:"date_to"`
	Mapping            reconciliation.ColumnMapping `json:"mapping"`
}

// ReconcileProviderBill 导入供应商账单 CSV 并与本地用量对账（P0-1）。
// 只读取本地 usage 记录，不上传任何账单或提示词内容。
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
