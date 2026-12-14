package repository_test

import (
	"testing"

	"jizhang/internal/model"
	"jizhang/internal/repository"
)

func TestReimbursementRepository(t *testing.T) {
	db := newTestDB(t)
	r := repository.NewReimbursementRepo(db)
	a := model.ExpenseReimbursement{ExpenseID: 1, IncomeID: 3, Amount: dec("10.22"), OwnerID: 1}
	b := a
	b.ExpenseID = 2
	b.Amount = dec("2.09")
	must(t, r.Create(&a))
	must(t, r.Create(&b))
	copy := a
	copy.ID = 0
	copy.IncomeID = 4
	if r.Create(&copy) == nil {
		t.Fatal("duplicate expense accepted")
	}
	used, err := r.Used(3)
	must(t, err)
	if !used.Equal(dec("12.31")) {
		t.Fatal(used)
	}
	link, err := r.ForExpense(1)
	must(t, err)
	must(t, r.Remove(link))
	copy.ID = 0
	must(t, r.Create(&copy))
	if copy.ID == link.ID || r.Remove(link) == nil {
		t.Fatal("reused link")
	}
}
