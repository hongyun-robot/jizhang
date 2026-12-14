package service

import (
	"encoding/json"
	"testing"
	"time"

	"jizhang/internal/model"
	"jizhang/internal/repository"
)

type reimbursementCache map[string]string

func (c reimbursementCache) Get(k string) (string, bool, error) { v, ok := c[k]; return v, ok, nil }

func (c reimbursementCache) Set(k, v string, _ time.Duration) error { c[k] = v; return nil }

func (c reimbursementCache) DelByPrefix(string) error { clear(c); return nil }

func TestReimbursementStatistics(t *testing.T) {
	e := newBudgetEnv(t)
	root, leaf, _, _, _, salaryID := e.seedCats(t)
	cash, bank := e.seedAccounts(t)
	u := adminUser()
	limit := "150"
	mustOK(t, e.budget.Set("2025-12", BudgetSetInput{Items: []BudgetSetItem{{CategoryID: root, Amount: &limit}}}))
	a := mustCreate(t, e.txn, u, e.expense(t, cash.ID, leaf, "200", "2025-12-31"))
	b := mustCreate(t, e.txn, u, TxnInput{AccountID: bank.ID, CategoryID: salaryID, Kind: model.TxnIncome, Amount: dec("8300"), EntryDate: mustDate(t, "2026-01-05")})
	repo := repository.NewStatsRepo(e.accRepo.DB())
	stats := NewStatsService(repo, e.accRepo, e.catRepo, e.periods, reimbursementCache{}).ForUser(u)
	e.txn.OnWrite = stats.InvalidateAll
	check := func(income, expense string, hit bool) {
		raw, cached, err := stats.ComparePeriod("2026-01")
		mustOK(t, err)
		var view compareResponse
		mustOK(t, json.Unmarshal(raw, &view))
		if hit != cached || !view.Current.Income.Equal(dec(income)) || !view.Previous.Expense.Equal(dec(expense)) {
			t.Fatal(cached, view)
		}
		budget, err := e.budget.Get("2025-12")
		mustOK(t, err)
		if budget.Total.Consumed != expense || budget.Categories[0].Consumed != expense {
			t.Fatal(budget)
		}
	}
	check("8300", "200.00", false)
	check("8300", "200.00", true)
	out, err := e.txn.Reimburse(u, a.ID, reimbursementRequest(a, b, "8300"))
	mustOK(t, err)
	check("8100", "0.00", false)
	personal := repo.ForOwner(1)
	days, err := personal.DailyTotals(a.EntryDate, b.EntryDate)
	mustOK(t, err)
	if len(days) != 2 || !days[0].Expense.IsZero() || !days[1].Income.Equal(dec("8100")) {
		t.Fatal(days)
	}
	groups, err := personal.CategoryTotals(b.EntryDate, b.EntryDate)
	mustOK(t, err)
	if len(groups) != 1 || !groups[0].Total.Equal(dec("8100")) {
		t.Fatal(groups)
	}
	totals, err := personal.PeriodTotals(2026)
	mustOK(t, err)
	if len(totals) != 1 || !totals[0].Income.Equal(dec("8100")) {
		t.Fatal(totals)
	}
	other, err := repo.ForOwner(2).CategoryTotals(a.EntryDate, b.EntryDate)
	mustOK(t, err)
	if len(other) > 0 {
		t.Fatal(other)
	}
	nets, err := personal.DailyAccountNets(b.EntryDate)
	mustOK(t, err)
	if len(nets) != 2 || !nets[0].Net.Equal(dec("-200")) || !nets[1].Net.Equal(dec("8300")) {
		t.Fatal(nets)
	}
	mustOK(t, e.txn.UndoReimbursement(u, a.ID, out.Link.ID))
	check("8300", "200.00", false)
	notes, err := e.notifs.List(model.NotifBudgetOverdue)
	mustOK(t, err)
	if len(notes) != 1 {
		t.Fatal(notes)
	}
	mustOK(t, e.accRepo.DB().Migrator().DropTable(&model.ExpenseReimbursement{}))
	if _, _, err = e.txn.List(u, repository.TxnFilter{}); err == nil {
		t.Fatal("missing links silently ignored")
	}
}
