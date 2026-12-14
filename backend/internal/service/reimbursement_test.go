package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jizhang/internal/model"
	"jizhang/internal/repository"
)

func salary(t *testing.T, e *voucherEnv, amount string) *model.Transaction {
	t.Helper()
	c := model.Category{OwnerID: testOwner(1), Name: "工资" + amount, Kind: model.KindIncome}
	mustOK(t, e.db.Create(&c).Error)
	row, err := e.txn.Create(adminUser(), TxnInput{Kind: model.TxnIncome, Amount: dec(amount), AccountID: e.account, EntryDate: vdate(t, "2026-11-01"), CategoryID: c.ID, Note: "工资"})
	mustOK(t, err)
	return row
}

func reimbursementRequest(a, b *model.Transaction, available string) ReimbursementInput {
	return ReimbursementInput{b.ID, a.Amount, b.Amount, dec(available)}
}

func TestReimbursementFlow(t *testing.T) {
	e := newLiabilityEnv(t)
	u := adminUser()
	a := e.spend(t, "200", "2026-10-15")
	b := e.spend(t, "100", "2026-10-15")
	s := e.txn
	rows, count, err := s.ReimbursementRows(u, a.ID, repository.TxnFilter{}, true)
	mustOK(t, err)
	if count != 0 || len(rows) != 0 {
		t.Fatal(rows)
	}
	wage := salary(t, e.voucherEnv, "8300")
	start := "2026-11-01"
	rows, count, err = s.ReimbursementRows(u, a.ID, repository.TxnFilter{StartDate: &start, Keyword: "工资"}, true)
	mustOK(t, err)
	if count != 1 || rows[0].ID != wage.ID || rows[0].EntryDate != start || !rows[0].Available.Equal(wage.Amount) {
		t.Fatal(rows)
	}
	dirty, periods := 0, 0
	s.OnWrite = func() { dirty++ }
	s.OnWritePeriod = func(keys ...string) { periods += len(keys) }
	req := reimbursementRequest(a, wage, "8300")
	result, err := s.Reimburse(u, a.ID, req)
	mustOK(t, err)
	again, err := s.Reimburse(u, a.ID, req)
	mustOK(t, err)
	if result.Link.ID != again.Link.ID || !result.Available.Equal(dec("8100")) {
		t.Fatal(again)
	}
	if _, err = s.Reimburse(u, b.ID, reimbursementRequest(b, wage, "8300")); !errors.Is(err, ErrReimbursementChanged) {
		t.Fatal(err)
	}
	if dirty != 1 || periods != 2 {
		t.Fatal(dirty, periods)
	}
	second, err := s.Reimburse(u, b.ID, reimbursementRequest(b, wage, "8100"))
	mustOK(t, err)
	if !second.Available.Equal(dec("8000")) {
		t.Fatal(second)
	}
	rows, count, err = s.ReimbursementRows(u, wage.ID, repository.TxnFilter{PageSize: 1, Page: 2}, false)
	mustOK(t, err)
	if count != 2 || len(rows) != 1 || rows[0].ID != a.ID {
		t.Fatal(rows, count)
	}
	rows, _, err = s.ReimbursementRows(u, a.ID, repository.TxnFilter{}, false)
	mustOK(t, err)
	if len(rows) != 1 || !rows[0].Used.Equal(dec("300")) {
		t.Fatal(rows)
	}
	if !e.state(t).Summary.TotalDebt.Equal(dec("300")) {
		t.Fatal("debt changed")
	}
	e.balance(t, "9300")
	for _, id := range []int64{a.ID, wage.ID} {
		if err = s.Delete(u, id); !errors.Is(err, ErrReimbursed) {
			t.Fatal(err)
		}
		if _, err = s.Update(u, id, TxnInput{}); !errors.Is(err, ErrReimbursed) {
			t.Fatal(err)
		}
	}
	refund := TxnInput{Kind: model.TxnRefund, Amount: dec("1"), EntryDate: a.EntryDate, RelatedTxnID: a.ID}
	if _, err = s.Create(u, refund); !errors.Is(err, ErrReimbursed) {
		t.Fatal(err)
	}
	_, err = e.svcL.CreatePlan(u, InstallmentInput{AccountID: e.card, SourceTxnID: a.ID, TermCount: 2, RequestKey: uuid.NewString()})
	if !errors.Is(err, ErrReimbursed) {
		t.Fatal(err)
	}
	viewer := &model.User{ID: 1, Role: model.RoleViewer}
	if err = s.UndoReimbursement(viewer, a.ID, result.Link.ID); !errors.Is(err, ErrTxnForbidden) {
		t.Fatal(err)
	}
	minAmount := "8200"
	f := repository.TxnFilter{AmountMin: &minAmount, Kind: model.TxnIncome, PageSize: 1}
	list, total, err := s.List(viewer, f)
	mustOK(t, err)
	if total != 1 || !list[0].IncomeEffect.Equal(dec("8000")) || !list[0].Amount.Equal(dec("8300")) {
		t.Fatal(list)
	}
	csv, err := s.ExportCSV(viewer, f)
	mustOK(t, err)
	if !strings.Contains(string(csv), "计入收入 8000.00") || strings.Count(string(csv), "\r\n") != 2 {
		t.Fatal(string(csv))
	}
	x, err := s.XLSXRows(context.Background(), viewer, repository.TxnFilter{Kind: model.TxnExpense})
	mustOK(t, err)
	if len(x) != 2 || x[0].Expense != 0 || x[0].Balance != -100 || x[0].Cells[8] != "已报销" || x[0].Cells[14] != "" {
		t.Fatal(x)
	}
	e.expense(t, "2026-10", "0")
	p, err := e.closing.Preview("2026-11")
	mustOK(t, err)
	if !p.Income.Equal(dec("8000")) {
		t.Fatal(p)
	}
	mustOK(t, s.UndoReimbursement(u, a.ID, result.Link.ID))
	e.expense(t, "2026-10", "200")
	if err = s.Delete(u, wage.ID); !errors.Is(err, ErrReimbursed) {
		t.Fatal(err)
	}
	_, err = s.Reimburse(u, a.ID, reimbursementRequest(a, wage, "8200"))
	mustOK(t, err)
	if err = s.UndoReimbursement(u, a.ID, result.Link.ID); !errors.Is(err, ErrReimbursementChanged) {
		t.Fatal(err)
	}
	_, err = e.closing.Close(u, "2026-11")
	mustOK(t, err)
	if err = s.UndoReimbursement(u, b.ID, second.Link.ID); !errors.Is(err, ErrTxnClosedPeriod) {
		t.Fatal(err)
	}
	e.balance(t, "9300")
}

func TestReimbursementLimits(t *testing.T) {
	e := newVoucherEnv(t)
	u := adminUser()
	wage := salary(t, e, "300")
	expense := func(amount string) *model.Transaction {
		a, err := e.txn.Create(u, TxnInput{Kind: model.TxnExpense, AccountID: e.account, CategoryID: e.category, Amount: dec(amount), EntryDate: wage.EntryDate})
		mustOK(t, err)
		return a
	}
	a, b, c := expense("199.99"), expense("100.01"), expense("100.02")
	mustOK(t, e.db.Model(b).Update("source", model.SourceRecurring).Error)
	_, err := e.txn.Reimburse(u, a.ID, reimbursementRequest(a, wage, "300"))
	mustOK(t, err)
	_, err = e.txn.Reimburse(u, c.ID, reimbursementRequest(c, wage, "100.01"))
	if !errors.Is(err, ErrReimbursementLimit) {
		t.Fatal(err)
	}
	_, total, err := e.txn.ReimbursementRows(u, b.ID, repository.TxnFilter{}, true)
	mustOK(t, err)
	if total != 1 {
		t.Fatal(total)
	}
	out, err := e.txn.Reimburse(u, b.ID, reimbursementRequest(b, wage, "100.01"))
	mustOK(t, err)
	if !out.Available.IsZero() {
		t.Fatal(out)
	}
	_, err = e.txn.Create(u, TxnInput{Kind: model.TxnRefund, RelatedTxnID: c.ID, Amount: dec("1"), EntryDate: wage.EntryDate})
	mustOK(t, err)
	if _, _, err = e.txn.ReimbursementRows(u, c.ID, repository.TxnFilter{}, true); !errors.Is(err, ErrTxnRefundsExist) {
		t.Fatal(err)
	}
	if _, _, err = e.txn.ReimbursementRows(&model.User{ID: 3, Role: model.RoleAdmin}, wage.ID, repository.TxnFilter{}, false); !errors.Is(err, ErrTxnForbidden) {
		t.Fatal(err)
	}
	e.buy(t, "10", 1, "")
	var purchase model.Transaction
	mustOK(t, e.db.Where("purpose=?", model.PurposeVoucherPurchase).First(&purchase).Error)
	if _, _, err = e.txn.ReimbursementRows(u, purchase.ID, repository.TxnFilter{}, true); !errors.Is(err, ErrReimbursementInvalid) {
		t.Fatal(err)
	}
}

func TestReimbursementRollbackAndRefundReassignment(t *testing.T) {
	e := newVoucherEnv(t)
	u := adminUser()
	wage := salary(t, e, "200")
	input := TxnInput{Kind: model.TxnExpense, Amount: dec("100"), AccountID: e.account, CategoryID: e.category, EntryDate: wage.EntryDate}
	expense := mustCreate(t, e.txn, u, input)
	req := reimbursementRequest(expense, wage, "200")
	dirty := 0
	e.txn.OnWrite = func() { dirty++ }
	mustOK(t, e.db.Exec("CREATE TRIGGER fail_link AFTER INSERT ON expense_reimbursements BEGIN SELECT RAISE(ABORT,'test rollback'); END").Error)
	if _, err := e.txn.Reimburse(u, expense.ID, req); err == nil {
		t.Fatal("insert failure ignored")
	}
	link, err := e.txn.reimbursements().ForExpense(expense.ID)
	mustOK(t, err)
	if link != nil || dirty != 0 {
		t.Fatal(link, dirty)
	}
	mustOK(t, e.db.Exec("DROP TRIGGER fail_link").Error)
	saved, err := e.txn.Reimburse(u, expense.ID, req)
	mustOK(t, err)
	refund := TxnInput{Kind: model.TxnRefund, Amount: dec("1"), AccountID: e.account, EntryDate: wage.EntryDate}
	row := mustCreate(t, e.txn, u, refund)
	refund.RelatedTxnID = expense.ID
	if _, err = e.txn.Update(u, row.ID, refund); !errors.Is(err, ErrReimbursed) {
		t.Fatal(err)
	}
	unchanged, err := e.txn.GetByID(row.ID)
	mustOK(t, err)
	if unchanged.RelatedTxnID != nil {
		t.Fatal("refund reassigned")
	}
	mustOK(t, e.txn.UndoReimbursement(u, expense.ID, saved.Link.ID))
	_, err = e.txn.Update(u, row.ID, refund)
	mustOK(t, err)
	mustOK(t, e.txn.Delete(u, wage.ID))
}
