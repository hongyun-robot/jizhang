package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"jizhang/internal/liability"
	"jizhang/internal/middleware"
	"jizhang/internal/model"
	"jizhang/internal/repository"
	"jizhang/internal/response"
	"jizhang/internal/service"
)

type txnHandler struct {
	svc *service.TransactionService
}

// NewTxn 流水处理器。
func NewTxn(svc *service.TransactionService) *txnHandler {
	return &txnHandler{svc: svc}
}

type txnReq struct {
	Purpose              json.RawMessage               `json:"purpose"`
	VoucherEventID       json.RawMessage               `json:"voucher_event_id"`
	FundEventID          json.RawMessage               `json:"fund_event_id"`
	GoldEventID          json.RawMessage               `json:"gold_event_id"`
	WealthEventID        json.RawMessage               `json:"wealth_event_id"`
	WealthCashYieldID    json.RawMessage               `json:"wealth_cash_yield_id"`
	WealthCash           *service.WealthCashFlowInput  `json:"wealth_cash"`
	WealthCashTimings    []service.WealthCashFlowInput `json:"wealth_cash_timings"`
	VoucherID            json.RawMessage               `json:"voucher_id"`
	Source               json.RawMessage               `json:"source"`
	InstallmentPlanID    json.RawMessage               `json:"installment_plan_id"`
	LiabilityTermID      json.RawMessage               `json:"liability_term_id"`
	LiabilityOperationID json.RawMessage               `json:"liability_operation_id"`
	Kind                 model.TxnKind                 `json:"kind" binding:"required"`
	Amount               string                        `json:"amount" binding:"required"`
	AccountID            int64                         `json:"account_id"` // 必填语义由服务层校验；退款带关联时可省略（按原支出预填）
	TransferAccountID    int64                         `json:"transfer_account_id"`
	CategoryID           int64                         `json:"category_id"`
	RelatedTxnID         int64                         `json:"related_txn_id"` // 退款关联原支出，0=无
	EntryDate            string                        `json:"entry_date" binding:"required"`
	Note                 string                        `json:"note" binding:"max=255"`
	Platform             string                        `json:"platform"`
}

func (r *txnReq) parse() (service.TxnInput, bool) {
	if r.hasReservedFields() {
		return service.TxnInput{}, false
	}
	amt, err := decimal.NewFromString(r.Amount)
	if err != nil {
		return service.TxnInput{}, false
	}
	d, err := time.ParseInLocation("2006-01-02", r.EntryDate, time.Local)
	if err != nil {
		return service.TxnInput{}, false
	}
	return service.TxnInput{
		Kind:              r.Kind,
		Amount:            amt,
		AccountID:         r.AccountID,
		TransferAccountID: r.TransferAccountID,
		CategoryID:        r.CategoryID,
		RelatedTxnID:      r.RelatedTxnID,
		EntryDate:         d,
		Note:              r.Note,
		Platform:          r.Platform,
		WealthCash:        r.WealthCash,
		WealthCashTimings: r.WealthCashTimings,
	}, true
}

func (r *txnReq) hasReservedFields() bool {
	return len(r.Purpose)+len(r.VoucherEventID)+len(r.FundEventID)+len(r.GoldEventID)+len(r.WealthEventID)+len(r.WealthCashYieldID)+len(r.VoucherID)+len(r.Source)+len(r.InstallmentPlanID)+len(r.LiabilityTermID)+len(r.LiabilityOperationID) > 0
}

func mapTxnErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, liability.ErrSetup), errors.Is(err, liability.ErrManaged), errors.Is(err, liability.ErrConflict), errors.Is(err, liability.ErrInvariant):
		response.Conflict(c, err.Error())
	case errors.Is(err, service.ErrTxnNotFound):
		response.NotFound(c, err.Error())
	case errors.Is(err, service.ErrTxnForbidden):
		response.Forbidden(c, err.Error())
	case errors.Is(err, service.ErrReimbursed), errors.Is(err, service.ErrReimbursementChanged), errors.Is(err, service.ErrReimbursementLimit), errors.Is(err, service.ErrTxnClosedPeriod), errors.Is(err, service.ErrWealthCashSetup):
		response.Conflict(c, err.Error())
	case errors.Is(err, service.ErrReimbursementInvalid), errors.Is(err, service.ErrTxnAmountInvalid),
		errors.Is(err, service.ErrWealthCashFlow),
		errors.Is(err, service.ErrTxnAccountInvalid),
		errors.Is(err, service.ErrTxnCategoryInvalid),
		errors.Is(err, service.ErrTxnTransferSame),
		errors.Is(err, service.ErrTxnKindInvalid),
		errors.Is(err, service.ErrTxnDateInvalid),
		errors.Is(err, service.ErrTxnRelatedInvalid),
		errors.Is(err, service.ErrTxnPlatformInvalid):
		response.Invalid(c, err.Error())
	case errors.Is(err, service.ErrTxnRefundsExist):
		response.Conflict(c, err.Error())
	case errors.Is(err, service.ErrTxnVoucherManaged):
		response.Conflict(c, err.Error())
	case errors.Is(err, service.ErrFundManaged), errors.Is(err, service.ErrGoldManaged), errors.Is(err, service.ErrWealthManaged):
		response.Conflict(c, err.Error())
	default:
		response.Internal(c, "操作失败")
	}
}

// Create POST /api/v1/transactions
func (h *txnHandler) Create(c *gin.Context) {
	var req txnReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Invalid(c, "类型、金额、发生日期必填")
		return
	}
	in, ok := req.parse()
	if req.hasReservedFields() {
		response.Invalid(c, "券生成的记录请到券详情处理")
		return
	}
	if !ok {
		response.Invalid(c, response.MsgInvalidAmount)
		return
	}
	t, err := h.svc.Create(middleware.CurrentUser(c), in)
	if err != nil {
		mapTxnErr(c, err)
		return
	}
	response.OK(c, t)
}

// Update PUT /api/v1/transactions/:id
func (h *txnHandler) Update(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req txnReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Invalid(c, "类型、金额、发生日期必填")
		return
	}
	in, ok := req.parse()
	if req.hasReservedFields() {
		response.Invalid(c, "券生成的记录请到券详情处理")
		return
	}
	if !ok {
		response.Invalid(c, response.MsgInvalidAmount)
		return
	}
	t, err := h.svc.Update(middleware.CurrentUser(c), id, in)
	if err != nil {
		mapTxnErr(c, err)
		return
	}
	response.OK(c, t)
}

// Delete DELETE /api/v1/transactions/:id
func (h *txnHandler) Delete(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.svc.Delete(middleware.CurrentUser(c), id); err != nil {
		mapTxnErr(c, err)
		return
	}
	response.OK(c, nil)
}

type txnListQuery struct {
	PeriodKey    string `form:"period_key"`
	StartDate    string `form:"start_date"`
	EndDate      string `form:"end_date"`
	Kind         string `form:"kind"`
	AccountID    int64  `form:"account_id"`
	CategoryID   int64  `form:"category_id"`
	AmountMin    string `form:"amount_min"`
	AmountMax    string `form:"amount_max"`
	Keyword      string `form:"keyword"`
	RelatedTxnID int64  `form:"related_txn_id"`
	Page         int    `form:"page"`
	PageSize     int    `form:"page_size"`
	Order        string `form:"order" binding:"omitempty,oneof=custom"`
}

// buildFilter 查询参数 → 过滤条件（List 与 Export 共用，保证导出与列表同一套筛选语义）。
func buildFilter(q txnListQuery) repository.TxnFilter {
	f := repository.TxnFilter{
		PeriodKey:    q.PeriodKey,
		Kind:         model.TxnKind(q.Kind),
		AccountID:    q.AccountID,
		CategoryID:   q.CategoryID,
		Keyword:      q.Keyword,
		RelatedTxnID: q.RelatedTxnID,
		Page:         q.Page,
		PageSize:     q.PageSize,
		CustomOrder:  q.Order == "custom",
	}
	if q.AmountMin != "" {
		f.AmountMin = &q.AmountMin
	}
	if q.AmountMax != "" {
		f.AmountMax = &q.AmountMax
	}
	if q.StartDate != "" {
		f.StartDate = &q.StartDate
	}
	if q.EndDate != "" {
		f.EndDate = &q.EndDate
	}
	return f
}

// List GET /api/v1/transactions
func (h *txnHandler) List(c *gin.Context) {
	var q txnListQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		response.Invalid(c, "查询参数无效")
		return
	}
	list, total, err := h.svc.List(middleware.CurrentUser(c), buildFilter(q))
	if err != nil {
		mapTxnErr(c, err)
		return
	}
	page := q.Page
	if page < 1 {
		page = 1
	}
	size := q.PageSize
	if size < 1 || size > 100 {
		size = 20
	}
	response.OK(c, gin.H{
		"total":     total,
		"page":      page,
		"page_size": size,
		"items":     list,
	})
}

// Export keeps the legacy CSV default; the UI explicitly requests XLSX.
func (h *txnHandler) Export(c *gin.Context) {
	format := c.Query("format")
	if format != "" && format != "csv" && format != "xlsx" {
		response.Invalid(c, "导出格式无效，请选择 Excel 或 CSV")
		return
	}
	var q txnListQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		response.Invalid(c, "查询参数无效")
		return
	}
	if format == "xlsx" {
		ctx, cancel := context.WithTimeout(c.Request.Context(), service.XLSXTimeout)
		defer cancel()
		path, err := h.svc.ExportXLSX(ctx, middleware.CurrentUser(c), buildFilter(q))
		if err != nil {
			switch {
			case errors.Is(err, service.ErrExportTooLarge):
				response.Fail(c, http.StatusRequestEntityTooLarge, response.CodeInvalidParams, err.Error())
			case errors.Is(err, context.DeadlineExceeded):
				response.Fail(c, http.StatusGatewayTimeout, response.CodeInternal, "导出超时，请缩小筛选范围后重试")
			case errors.Is(err, service.ErrExportAssociation):
				response.Internal(c, service.ErrExportAssociation.Error())
			default:
				mapTxnErr(c, err)
			}
			return
		}
		defer os.Remove(path)
		c.Header("Cache-Control", "no-store")
		c.Header("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		c.FileAttachment(path, fmt.Sprintf("transactions-%s.xlsx", time.Now().Format("2006-01-02")))
		return
	}
	data, err := h.svc.ExportCSV(middleware.CurrentUser(c), buildFilter(q))
	if err != nil {
		mapTxnErr(c, err)
		return
	}
	name := fmt.Sprintf("transactions-%s.csv", time.Now().Format("2006-01-02"))
	c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
	c.Data(http.StatusOK, "text/csv; charset=utf-8", data)
}
