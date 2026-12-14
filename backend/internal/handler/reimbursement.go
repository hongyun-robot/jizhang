package handler

import (
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"jizhang/internal/middleware"
	"jizhang/internal/response"
	"jizhang/internal/service"
)

func (h *txnHandler) ReimbursementRows(candidates bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := pathID(c)
		if !ok {
			return
		}
		var q txnListQuery
		if err := c.ShouldBindQuery(&q); err != nil {
			response.Invalid(c, "查询参数无效")
			return
		}
		for _, date := range []string{q.StartDate, q.EndDate} {
			if date != "" {
				if _, err := time.Parse("2006-01-02", date); err != nil {
					response.Invalid(c, "日期格式无效")
					return
				}
			}
		}
		if q.StartDate > q.EndDate && q.EndDate != "" {
			response.Invalid(c, "起止日期无效")
			return
		}
		rows, total, err := h.svc.ReimbursementRows(middleware.CurrentUser(c), id, buildFilter(q), candidates)
		if err != nil {
			mapTxnErr(c, err)
			return
		}
		response.OK(c, gin.H{"items": rows, "total": total})
	}
}

func (h *txnHandler) Reimburse(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var in service.ReimbursementInput
	if c.ShouldBindJSON(&in) != nil || !in.ExpenseAmount.IsPositive() || !in.IncomeAmount.IsPositive() || !in.Available.IsPositive() {
		response.Invalid(c, "请核对报销金额和收入")
		return
	}
	result, err := h.svc.Reimburse(middleware.CurrentUser(c), id, in)
	if err != nil {
		mapTxnErr(c, err)
		return
	}
	response.OK(c, result)
}

func (h *txnHandler) UndoReimbursement(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	link, err := strconv.ParseInt(c.Param("linkId"), 10, 64)
	if err != nil || link <= 0 {
		response.Invalid(c, "报销关联无效")
		return
	}
	if err = h.svc.UndoReimbursement(middleware.CurrentUser(c), id, link); err != nil {
		mapTxnErr(c, err)
		return
	}
	response.OK(c, nil)
}
