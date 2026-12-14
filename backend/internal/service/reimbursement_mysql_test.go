package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"gorm.io/gorm"

	"jizhang/internal/model"
	"jizhang/internal/repository"
)

func reimbursementMySQL(t *testing.T) (*voucherEnv, func(string)) {
	t.Helper()
	db, migrate := catalogMySQL(t)
	files, err := filepath.Glob(filepath.Join("..", "..", "migrations", "*.up.sql"))
	mustOK(t, err)
	for _, file := range files {
		name := filepath.Base(file)
		if name >= "000012" && name < "000024" {
			migrate(name)
		}
	}
	mustOK(t, db.Exec("INSERT INTO users(id,username,password_hash,role,status) VALUES(1,'reimb-admin','hash','admin','active')").Error)
	return seedVoucherEnv(t, db), migrate
}

func TestReimbursementMySQLMigration(t *testing.T) {
	e, migrate := reimbursementMySQL(t)
	db := e.db
	a := model.Transaction{Kind: model.TxnExpense, Amount: dec("200"), AccountID: e.account, CreatedBy: 1, Source: model.SourceManual, Purpose: model.PurposeRegular, EntryDate: vdate(t, "2026-10-02"), PeriodKey: "2026-10"}
	b := a
	b.Kind = model.TxnIncome
	b.Amount = dec("8300")
	mustOK(t, db.Create(&a).Error)
	mustOK(t, db.Create(&b).Error)
	e.balance(t, "9100")
	const up = "000024_expense_reimbursements.up.sql"
	const down = "000024_expense_reimbursements.down.sql"
	migrate(up)
	migrate(down)
	migrate(up)
	link := model.ExpenseReimbursement{OwnerID: 1, CreatedBy: 1, ExpenseID: a.ID, IncomeID: b.ID, Amount: a.Amount}
	mustOK(t, db.Create(&link).Error)
	stats := repository.NewStatsRepo(db).ForOwner(1)
	periods, err := stats.PeriodTotals(2026)
	mustOK(t, err)
	if len(periods) != 1 || !periods[0].Income.Equal(dec("8100")) || !periods[0].Expense.IsZero() {
		t.Fatal(periods)
	}
	// DATE 取数据库实际保存的日历日，兼容本机 Local 和独立测试库 UTC 两种 DSN。
	var stored model.Transaction
	mustOK(t, db.First(&stored, a.ID).Error)
	cats, err := stats.CategoryTotals(stored.EntryDate, stored.EntryDate)
	mustOK(t, err)
	if len(cats) != 2 {
		t.Fatal(cats)
	}
	sql, err := os.ReadFile(filepath.Join("..", "..", "migrations", down))
	mustOK(t, err)
	if db.Exec(string(sql)).Error == nil {
		t.Fatal("unsafe downgrade")
	}
	for _, id := range []int64{a.ID, b.ID} {
		if db.Delete(&model.Transaction{}, id).Error == nil {
			t.Fatal("deleted linked row")
		}
	}
	mustOK(t, db.First(&link, link.ID).Error)
	e.balance(t, "9100")
}

func TestReimbursementMySQLConcurrent(t *testing.T) {
	e, migrate := reimbursementMySQL(t)
	migrate("000024_expense_reimbursements.up.sql")
	u := adminUser()
	wage := salary(t, e, "100")
	other := salary(t, e, "120")
	spend := func() *model.Transaction {
		a, err := e.txn.Create(u, TxnInput{Kind: model.TxnExpense, Amount: dec("80"), AccountID: e.account, CategoryID: e.category, EntryDate: vdate(t, "2026-10-02")})
		mustOK(t, err)
		return a
	}
	pair := func(a, b func() error, bothAllowed bool) {
		t.Helper()
		var wg sync.WaitGroup
		start := make(chan struct{})
		var first, second error
		wg.Go(func() { <-start; first = a() })
		wg.Go(func() { <-start; second = b() })
		close(start)
		wg.Wait()
		if (first != nil && second != nil) || (!bothAllowed && first == nil && second == nil) {
			t.Fatal(first, second)
		}
	}
	apply := func(a, b *model.Transaction) func() error {
		return func() error {
			_, err := e.txn.Reimburse(u, a.ID, reimbursementRequest(a, b, b.Amount.String()))
			return err
		}
	}
	a, b := spend(), spend()
	rows, num, err := e.txn.ReimbursementRows(u, a.ID, repository.TxnFilter{Keyword: "工资"}, true)
	mustOK(t, err)
	if num != 2 || len(rows) != 2 {
		t.Fatal(rows)
	}
	pair(apply(a, wage), apply(b, wage), false)
	used, err := e.txn.reimbursements().Used(wage.ID)
	mustOK(t, err)
	if !used.Equal(dec("80")) {
		t.Fatal(used)
	}
	var winner model.ExpenseReimbursement
	mustOK(t, e.db.First(&winner).Error)
	// The XLSX snapshot must retain the association even if it is undone just after reading the rows.
	changed := false
	mustOK(t, e.db.Callback().Query().After("gorm:query").Register("undo-during-snapshot", func(tx *gorm.DB) {
		if !changed && tx.Statement.Table == "transactions" {
			changed = true
			mustOK(t, e.txn.UndoReimbursement(u, winner.ExpenseID, winner.ID))
		}
	}))
	x, err := e.txn.XLSXRows(context.Background(), u, repository.TxnFilter{Kind: model.TxnIncome})
	mustOK(t, err)
	mustOK(t, e.db.Callback().Query().Remove("undo-during-snapshot"))
	if !changed || len(x) != 2 || x[1].Cells[8] != "含报销款 80.00，计入收入 20.00" {
		t.Fatal(x)
	}
	pair(apply(a, wage), apply(a, other), false)
	link, err := e.txn.reimbursements().ForExpense(a.ID)
	mustOK(t, err)
	mustOK(t, e.txn.UndoReimbursement(u, a.ID, link.ID))
	pair(apply(a, wage), func() error {
		_, err := e.txn.Create(u, TxnInput{Kind: model.TxnRefund, Amount: dec("1"), RelatedTxnID: a.ID, EntryDate: a.EntryDate})
		return err
	}, false)
	pair(apply(b, other), func() error { _, err := e.closing.Close(u, "2026-10"); return err }, true)
	c := model.Transaction{Kind: model.TxnExpense, Amount: dec("10"), AccountID: e.account, CategoryID: &e.category, EntryDate: vdate(t, "2026-09-01"), PeriodKey: "2026-09", CreatedBy: 1, Source: model.SourceManual, Purpose: model.PurposeRegular}
	mustOK(t, e.db.Create(&c).Error)
	_, err = e.closing.Close(u, "2026-09")
	mustOK(t, err)
	if err = apply(&c, wage)(); !errors.Is(err, ErrTxnClosedPeriod) {
		t.Fatal(err)
	}
}
