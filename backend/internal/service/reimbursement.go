package service

import (
	"errors"
	"fmt"

	"github.com/shopspring/decimal"

	"jizhang/internal/model"
	"jizhang/internal/repository"
)

var (
	ErrReimbursed           = errors.New("流水已关联报销，请先撤销报销")
	ErrReimbursementChanged = errors.New("报销关联或金额已变更，请刷新后重新核对")
	ErrReimbursementInvalid = errors.New("只能关联普通支出和普通收入")
	ErrReimbursementLimit   = errors.New("收入剩余可报销金额不足")
)

type ReimbursementInput struct {
	IncomeID      int64           `json:"income_id" binding:"required,gt=0"`
	ExpenseAmount decimal.Decimal `json:"expense_amount"`
	IncomeAmount  decimal.Decimal `json:"income_amount"`
	Available     decimal.Decimal `json:"available"`
}

type ReimbursementResult struct {
	Link      *model.ExpenseReimbursement `json:"link"`
	Available decimal.Decimal             `json:"available"`
}

func (s *TransactionService) reimbursements() *repository.ReimbursementRepo {
	return repository.NewReimbursementRepo(s.deps.Accounts.DB())
}

func (s *TransactionService) guardReimbursement(t *model.Transaction) error {
	if t.Kind == model.TxnExpense {
		link, err := s.reimbursements().ForExpense(t.ID)
		if err != nil {
			return err
		}
		if link != nil {
			return ErrReimbursed
		}
	} else if t.Kind == model.TxnIncome {
		used, err := s.reimbursements().Used(t.ID)
		if err != nil {
			return err
		}
		if used.IsPositive() {
			return ErrReimbursed
		}
	}
	return nil
}

func (s *TransactionService) reimbursementSide(actor *model.User, id int64, kind model.TxnKind, write bool) (*model.Transaction, error) {
	if !CanView(actor) || write && !CanCreateTransaction(actor) {
		return nil, ErrTxnForbidden
	}
	t, err := s.deps.Txns.GetByID(id)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, ErrTxnNotFound
	}
	if write && !CanModifyTransaction(actor, t.CreatedBy) {
		return nil, ErrTxnForbidden
	}
	if err = s.checkPostingOwnership(actor, t); err != nil {
		return nil, err
	}
	if t.CategoryID != nil {
		if err = checkCategoryOwnership(s.deps.Accounts.DB(), actor, *t.CategoryID); err != nil {
			return nil, err
		}
	}
	if (kind != "" && t.Kind != kind) || (t.Kind != model.TxnIncome && t.Kind != model.TxnExpense) ||
		t.Purpose != model.PurposeRegular || t.IsVoucher() || t.IsGoldManaged() || t.IsFundManaged() || t.IsWealthManaged() ||
		t.InstallmentPlanID != nil || t.LiabilityOperationID != nil || t.LiabilityTermID != nil ||
		t.TransferAccountID != nil || !t.Amount.IsPositive() {
		return nil, ErrReimbursementInvalid
	}
	if write {
		if err = s.guardOpen(t.PeriodKey); err != nil {
			return nil, fmt.Errorf("%s %w", t.PeriodKey, err)
		}
		if t.Kind == model.TxnExpense {
			has, err := s.deps.Txns.HasRefunds(t.ID)
			if err != nil {
				return nil, err
			}
			if has {
				return nil, ErrTxnRefundsExist
			}
		}
	}
	return t, nil
}

func (s *TransactionService) ReimbursementRows(actor *model.User, id int64, f repository.TxnFilter, candidates bool) ([]repository.ReimbursementRow, int64, error) {
	var kind model.TxnKind
	if candidates {
		kind = model.TxnExpense
	}
	t, err := s.reimbursementSide(actor, id, kind, candidates)
	if err != nil {
		return nil, 0, err
	}
	if candidates {
		if err = s.guardReimbursement(t); err != nil {
			return nil, 0, err
		}
	}
	f.PersonalOwnerID = actor.ID
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 || f.PageSize > 100 {
		f.PageSize = 20
	}
	return s.reimbursements().Rows(t, f, candidates, actor.Role == model.RoleMember)
}

func (s *TransactionService) reimbursementChanged(expense, income *model.Transaction) {
	s.fireWrite()
	if expense.PeriodKey == income.PeriodKey {
		s.firePeriods(expense.PeriodKey)
	} else {
		s.firePeriods(expense.PeriodKey, income.PeriodKey)
	}
}

func (s *TransactionService) Reimburse(actor *model.User, id int64, in ReimbursementInput) (*ReimbursementResult, error) {
	var out ReimbursementResult
	err := s.write(func(inner *TransactionService) error {
		expense, err := inner.reimbursementSide(actor, id, model.TxnExpense, true)
		if err != nil {
			return err
		}
		income, err := inner.reimbursementSide(actor, in.IncomeID, model.TxnIncome, true)
		if err != nil {
			return err
		}
		repo := inner.reimbursements()
		link, err := repo.ForExpense(id)
		if err != nil {
			return err
		}
		used, err := repo.Used(income.ID)
		if err != nil {
			return err
		}
		available := income.Amount.Sub(used)
		if link != nil {
			if link.IncomeID != income.ID || link.OwnerID != actor.ID {
				return ErrReimbursed
			}
			out = ReimbursementResult{link, available}
			return nil
		}
		if !in.ExpenseAmount.Equal(expense.Amount) || !in.IncomeAmount.Equal(income.Amount) || !in.Available.Equal(available) {
			return ErrReimbursementChanged
		}
		if available.LessThan(expense.Amount) {
			return ErrReimbursementLimit
		}
		link = &model.ExpenseReimbursement{OwnerID: actor.ID, CreatedBy: actor.ID, ExpenseID: id, IncomeID: income.ID, Amount: expense.Amount}
		if err = repo.Create(link); err != nil {
			return err
		}
		out = ReimbursementResult{link, available.Sub(expense.Amount)}
		inner.reimbursementChanged(expense, income)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *TransactionService) UndoReimbursement(actor *model.User, id, linkID int64) error {
	return s.write(func(inner *TransactionService) error {
		expense, err := inner.reimbursementSide(actor, id, model.TxnExpense, true)
		if err != nil {
			return err
		}
		repo := inner.reimbursements()
		link, err := repo.ForExpense(id)
		if err != nil {
			return err
		}
		if link == nil || link.ID != linkID || link.OwnerID != actor.ID {
			return ErrReimbursementChanged
		}
		income, err := inner.reimbursementSide(actor, link.IncomeID, model.TxnIncome, true)
		if err != nil {
			return err
		}
		if err = repo.Remove(link); err != nil {
			return err
		}
		inner.reimbursementChanged(expense, income)
		return nil
	})
}
