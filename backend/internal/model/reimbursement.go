package model

import (
	"time"

	"github.com/shopspring/decimal"
)

// ExpenseReimbursement 仅保存有效关联，撤销后再关联会生成新的 ID。
type ExpenseReimbursement struct {
	ID        int64           `gorm:"primaryKey" json:"id"`
	OwnerID   int64           `json:"-"`
	ExpenseID int64           `gorm:"uniqueIndex" json:"expense_id"`
	IncomeID  int64           `gorm:"index" json:"income_id"`
	Amount    decimal.Decimal `gorm:"type:decimal(12,2)" json:"amount"`
	CreatedBy int64           `json:"-"`
	CreatedAt time.Time       `json:"created_at"`
}
