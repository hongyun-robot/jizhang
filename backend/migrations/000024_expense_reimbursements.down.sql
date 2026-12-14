DROP PROCEDURE IF EXISTS reimbursement_rollback_guard;
CREATE PROCEDURE reimbursement_rollback_guard()
BEGIN
 IF EXISTS (SELECT 1 FROM expense_reimbursements) THEN
  SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='Active reimbursements exist; retain links and use a forward repair';
 END IF;
END;
CALL reimbursement_rollback_guard();
DROP PROCEDURE reimbursement_rollback_guard;
DROP TABLE expense_reimbursements;
