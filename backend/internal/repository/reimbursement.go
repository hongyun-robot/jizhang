package repository

import (
	"errors"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"jizhang/internal/model"
)

type ReimbursementRepo struct{ db *gorm.DB }

func NewReimbursementRepo(db *gorm.DB) *ReimbursementRepo { return &ReimbursementRepo{db} }

func (r *ReimbursementRepo) ForExpense(id int64) (*model.ExpenseReimbursement, error) {
	var link model.ExpenseReimbursement
	err := r.db.Where("expense_id = ?", id).First(&link).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &link, err
}

func (r *ReimbursementRepo) Used(id int64) (decimal.Decimal, error) {
	var result struct{ Used decimal.Decimal }
	err := r.db.Model(&model.ExpenseReimbursement{}).Select("ROUND(COALESCE(SUM(amount),0),2) AS used").Where("income_id = ?", id).Scan(&result).Error
	return result.Used, err
}

func (r *ReimbursementRepo) Create(link *model.ExpenseReimbursement) error {
	return r.db.Create(link).Error
}

func (r *ReimbursementRepo) Remove(link *model.ExpenseReimbursement) error {
	result := r.db.Where("expense_id = ? AND owner_id = ?", link.ExpenseID, link.OwnerID).Delete(link)
	if result.Error == nil && result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return result.Error
}

// ReimbursementRow 只返回核对所需的本人流水字段。
type ReimbursementRow struct {
	ID           int64           `json:"id"`
	LinkID       int64           `json:"link_id,omitempty"`
	AccountName  string          `json:"account_name"`
	CategoryName string          `json:"category_name"`
	EntryDate    string          `json:"entry_date"`
	PeriodKey    string          `json:"period_key"`
	Note         string          `json:"note"`
	Amount       decimal.Decimal `json:"amount"`
	Used         decimal.Decimal `json:"used"`
	Available    decimal.Decimal `json:"available"`
}

const usedSQL = "COALESCE((SELECT SUM(er.amount) FROM expense_reimbursements er WHERE er.income_id=transactions.id),0)"

func (r *ReimbursementRepo) Rows(t *model.Transaction, f TxnFilter, candidates, onlyCreated bool) ([]ReimbursementRow, int64, error) {
	q := r.db.Table("transactions").Joins("JOIN accounts a ON a.id=transactions.account_id AND a.owner_id=?", f.PersonalOwnerID).
		Joins("LEFT JOIN categories c ON c.id=transactions.category_id").
		Where("(transactions.category_id IS NULL OR c.owner_id=?)", f.PersonalOwnerID)
	columns := "transactions.id, transactions.entry_date, transactions.period_key, transactions.amount, transactions.note, a.name AS account_name, c.name AS category_name, ROUND(" + usedSQL + ",2) AS used"
	if candidates {
		q = q.Where(`transactions.kind='income' AND transactions.purpose='regular'
    AND transactions.transfer_account_id IS NULL AND transactions.installment_plan_id IS NULL
    AND transactions.liability_term_id IS NULL AND transactions.liability_operation_id IS NULL
    AND transactions.wealth_cash_yield_id IS NULL AND transactions.voucher_event_id IS NULL
    AND transactions.fund_event_id IS NULL AND transactions.gold_event_id IS NULL AND transactions.wealth_event_id IS NULL`).
			Where("NOT EXISTS (SELECT 1 FROM period_closings pc WHERE pc.period_key=transactions.period_key)").
			Where("ROUND((transactions.amount-"+usedSQL+")*100,0) >= ?", t.Amount.Shift(2).IntPart())
		if onlyCreated {
			q = q.Where("transactions.created_by=?", f.PersonalOwnerID)
		}
		if f.StartDate != nil {
			q = q.Where("transactions.entry_date >= ?", *f.StartDate)
		}
		if f.EndDate != nil {
			q = q.Where("transactions.entry_date <= ?", *f.EndDate)
		}
		if f.Keyword != "" {
			like := "%" + f.Keyword + "%"
			q = q.Where("(transactions.note LIKE ? OR transactions.platform LIKE ? OR c.name LIKE ? OR a.name LIKE ?)", like, like, like, like)
		}
	} else {
		columns += ", l.id AS link_id"
		if t.Kind == model.TxnExpense {
			q = q.Joins("JOIN expense_reimbursements l ON l.income_id=transactions.id AND l.expense_id=?", t.ID)
		} else {
			q = q.Joins("JOIN expense_reimbursements l ON l.expense_id=transactions.id AND l.income_id=?", t.ID)
		}
		q = q.Where("l.owner_id=?", f.PersonalOwnerID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return nil, 0, err
	}
	var rows []ReimbursementRow
	err := q.Select(columns).Order("transactions.entry_date DESC,transactions.id DESC").Offset((f.Page - 1) * f.PageSize).Limit(f.PageSize).Scan(&rows).Error
	for i := range rows {
		row := &rows[i]
		if len(row.EntryDate) > 10 {
			row.EntryDate = row.EntryDate[:10]
		}
		if candidates || t.Kind == model.TxnExpense {
			row.Available = row.Amount.Sub(row.Used)
		}
	}
	return rows, count, err
}

// LoadReimbursements 按原流水分批读取，不受对端日期、分页及筛选条件影响。
func LoadReimbursements(db *gorm.DB, rows []model.Transaction) error {
	for len(rows) > 0 {
		n := min(400, len(rows))
		index := make(map[int64]*model.Transaction, n)
		var expenses, incomes []int64
		for i := range rows[:n] {
			t := &rows[i]
			index[t.ID] = t
			switch t.Kind {
			case model.TxnExpense:
				expenses = append(expenses, t.ID)
			case model.TxnIncome:
				incomes = append(incomes, t.ID)
			}
		}
		rows = rows[n:]
		if len(expenses)+len(incomes) == 0 {
			continue
		}
		var links []model.ExpenseReimbursement
		if err := db.Where("expense_id IN ? OR income_id IN ?", expenses, incomes).Find(&links).Error; err != nil {
			return err
		}
		for _, l := range links {
			if t := index[l.ExpenseID]; t != nil {
				t.ReimbursementID = l.ID
				t.ReimbursedAmount = l.Amount
			}
			if t := index[l.IncomeID]; t != nil {
				t.ReimbursedAmount = t.ReimbursedAmount.Add(l.Amount)
			}
		}
	}
	return nil
}
