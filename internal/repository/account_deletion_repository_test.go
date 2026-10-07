package repository

import (
	"context"
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"golang.org/x/crypto/bcrypt"
)

func TestPrepareRegistrationEmailPurgesLegacySoftDeletedAccount(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("create sql mock: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id, COALESCE\\(is_deleted, FALSE\\)[\\s\\S]+FROM user_mobile").
		WithArgs("testing@example.com").
		WillReturnRows(sqlmock.NewRows([]string{"id", "is_deleted"}).AddRow(int64(44), true))
	for _, statement := range []string{
		"DELETE FROM session_user_mobile WHERE user_id = ?",
		"DELETE FROM otp_medical_record_claim_mobile WHERE user_id = ?",
		"DELETE FROM otp_password_reset_mobile WHERE user_id = ?",
		"DELETE FROM otp_user_mobile WHERE user_id = ?",
		"DELETE FROM otp_account_deletion_mobile WHERE user_id = ?",
	} {
		mock.ExpectExec(regexp.QuoteMeta(statement)).
			WithArgs(int64(44)).
			WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectExec(regexp.QuoteMeta("DELETE FROM auth_ticket_mobile WHERE email = ?")).
		WithArgs("testing@example.com").
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec(regexp.QuoteMeta("DELETE FROM otp_verif_email_mobile WHERE email = ?")).
		WithArgs("testing@example.com").
		WillReturnResult(sqlmock.NewResult(0, 3))
	mock.ExpectExec(regexp.QuoteMeta("DELETE FROM user_mobile WHERE id = ?")).
		WithArgs(int64(44)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	repo := NewAuthRepository(db)
	if err = repo.PrepareRegistrationEmail("testing@example.com"); err != nil {
		t.Fatalf("prepare soft-deleted testing account: %v", err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("stale auth data was not fully purged: %v", err)
	}
}

func TestPrepareRegistrationEmailNeverChangesActiveAccount(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("create sql mock: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id, COALESCE\\(is_deleted, FALSE\\)[\\s\\S]+FROM user_mobile").
		WithArgs("active@example.com").
		WillReturnRows(sqlmock.NewRows([]string{"id", "is_deleted"}).AddRow(int64(45), false))
	mock.ExpectRollback()

	repo := NewAuthRepository(db)
	err = repo.PrepareRegistrationEmail("active@example.com")
	if !errors.Is(err, ErrMobileAccountAlreadyActive) {
		t.Fatalf("active account should be preserved, got: %v", err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("active account triggered unexpected SQL: %v", err)
	}
}

func TestDeleteMobileAccountRemovesOnlyMobileAuthData(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("create sql mock: %v", err)
	}
	defer db.Close()

	otpHash, err := bcrypt.GenerateFromPassword([]byte("123456"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash otp: %v", err)
	}

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT email
		FROM user_mobile
		WHERE id = ?
		AND COALESCE(is_deleted, FALSE) = FALSE
		LIMIT 1
		FOR UPDATE
	`)).WithArgs(int64(17)).WillReturnRows(
		sqlmock.NewRows([]string{"email"}).AddRow("pasien@example.com"),
	)
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT id, COALESCE(otp_hash, ''), otp_code, attempt_count
		FROM otp_account_deletion_mobile
		WHERE user_id = ?
		AND is_used = FALSE
		AND expired_at > NOW()
		AND locked_at IS NULL
		ORDER BY id DESC
		LIMIT 1
		FOR UPDATE
	`)).WithArgs(int64(17)).WillReturnRows(
		sqlmock.NewRows([]string{"id", "otp_hash", "otp_code", "attempt_count"}).
			AddRow(int64(91), string(otpHash), "", 0),
	)

	for _, statement := range []string{
		"DELETE FROM session_user_mobile WHERE user_id = ?",
		"DELETE FROM otp_medical_record_claim_mobile WHERE user_id = ?",
		"DELETE FROM otp_password_reset_mobile WHERE user_id = ?",
		"DELETE FROM otp_user_mobile WHERE user_id = ?",
		"DELETE FROM otp_account_deletion_mobile WHERE user_id = ?",
	} {
		mock.ExpectExec(regexp.QuoteMeta(statement)).
			WithArgs(int64(17)).
			WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectExec(regexp.QuoteMeta("DELETE FROM auth_ticket_mobile WHERE email = ?")).
		WithArgs("pasien@example.com").
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec(regexp.QuoteMeta("DELETE FROM otp_verif_email_mobile WHERE email = ?")).
		WithArgs("pasien@example.com").
		WillReturnResult(sqlmock.NewResult(0, 3))
	mock.ExpectExec(regexp.QuoteMeta("DELETE FROM user_mobile WHERE id = ?")).
		WithArgs(int64(17)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	repo := NewAuthRepository(db)
	valid, err := repo.DeleteMobileAccount(context.Background(), 17, "123456")
	if err != nil {
		t.Fatalf("delete mobile account: %v", err)
	}
	if !valid {
		t.Fatal("valid deletion otp was rejected")
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unexpected SQL (clinical tables must not be touched): %v", err)
	}
}

func TestDeleteMobileAccountWrongOTPOnlyUpdatesAttempt(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("create sql mock: %v", err)
	}
	defer db.Close()

	otpHash, err := bcrypt.GenerateFromPassword([]byte("123456"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash otp: %v", err)
	}

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT email[\\s\\S]+FROM user_mobile").
		WithArgs(int64(17)).
		WillReturnRows(sqlmock.NewRows([]string{"email"}).AddRow("pasien@example.com"))
	mock.ExpectQuery("SELECT id, COALESCE\\(otp_hash, ''\\)[\\s\\S]+FROM otp_account_deletion_mobile").
		WithArgs(int64(17)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "otp_hash", "otp_code", "attempt_count"}).
			AddRow(int64(91), string(otpHash), "", 0))
	mock.ExpectExec("UPDATE otp_account_deletion_mobile[\\s\\S]+SET attempt_count").
		WithArgs(maxOTPVerificationAttempts, int64(91)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	repo := NewAuthRepository(db)
	valid, err := repo.DeleteMobileAccount(context.Background(), 17, "654321")
	if err != nil {
		t.Fatalf("verify wrong otp: %v", err)
	}
	if valid {
		t.Fatal("wrong deletion otp was accepted")
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unexpected SQL after invalid OTP: %v", err)
	}
}
