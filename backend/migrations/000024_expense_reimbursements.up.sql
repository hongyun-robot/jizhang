CREATE TABLE expense_reimbursements (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    owner_id BIGINT NOT NULL,
    expense_id BIGINT NOT NULL UNIQUE,
    income_id BIGINT NOT NULL,
    amount DECIMAL(12,2) NOT NULL CHECK (amount > 0),
    created_by BIGINT NOT NULL,
    created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    INDEX idx_reimbursement_income (income_id),
    FOREIGN KEY (expense_id) REFERENCES transactions(id) ON DELETE RESTRICT,
    FOREIGN KEY (income_id) REFERENCES transactions(id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
