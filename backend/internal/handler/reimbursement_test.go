package handler

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"jizhang/internal/model"
	"jizhang/internal/repository"
	"jizhang/internal/service"
)

func TestReimbursementAPI(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&model.Account{}, &model.Transaction{}, &model.Setting{}, &model.PeriodClosing{}, &model.ExpenseReimbursement{}); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{"INSERT INTO accounts(id,owner_id) VALUES(1,1),(2,2)", "INSERT INTO transactions(id,kind,account_id,amount,purpose,created_by,period_key) VALUES(1,'expense',1,20,'regular',1,'2026-01'),(2,'income',2,40,'regular',2,'2026-02'),(3,'income',1,40,'regular',1,'2026-02')"} {
		if err = db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	h := NewTxn(service.NewTransactionService(service.TxnDeps{Accounts: repository.NewAccountRepo(db), Txns: repository.NewTransactionRepo(db), Closings: repository.NewClosingRepo(db), Periods: service.NewPeriodService(repository.NewSettingRepo(db))}))
	actor := &model.User{ID: 1, Role: model.RoleViewer}
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("currentUser", actor) })
	r.PUT("/:id/reimbursement", h.Reimburse)
	check := func(id string, status int) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("PUT", "/1/reimbursement", strings.NewReader(`{"income_id":`+id+`,"expense_amount":"20","income_amount":"40","available":"40"}`))
		r.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("want %d got %d %s", status, w.Code, w.Body.String())
		}
	}
	check("3", 403)
	actor.Role = model.RoleAdmin
	check("2", 403)
	check("1", 400)
	if err = db.Create(&model.PeriodClosing{PeriodKey: "2026-02"}).Error; err != nil {
		t.Fatal(err)
	}
	check("3", 409)
}
