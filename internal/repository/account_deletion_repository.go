package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

var ErrMobileAccountAlreadyActive = errors.New("mobile account already active")

// PrepareRegistrationEmail removes legacy soft-deleted mobile accounts and
// stale authentication artifacts before a fresh OTP registration starts. An
// active account is never modified because registration must not become an
// account-takeover path.
func (r *AuthRepository) PrepareRegistrationEmail(email string) error {
	tx, err := r.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var userID int64
	var isDeleted bool
	err = tx.QueryRow(`
		SELECT id, COALESCE(is_deleted, FALSE)
		FROM user_mobile
		WHERE email = ?
		LIMIT 1
		FOR UPDATE
	`, email).Scan(&userID, &isDeleted)
	if errors.Is(err, sql.ErrNoRows) {
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	if !isDeleted {
		return ErrMobileAccountAlreadyActive
	}

	if err = deleteMobileAuthArtifactsTx(context.Background(), tx, userID, email); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM user_mobile WHERE id = ?", userID); err != nil {
		return err
	}

	return tx.Commit()
}

// CreateAccountDeletionOTP invalidates every previous deletion challenge for
// the same mobile user before creating a new five-minute challenge.
func (r *AuthRepository) CreateAccountDeletionOTP(userID int64, otpHash string) error {
	return createUserOTPChallenge(r.DB, "otp_account_deletion_mobile", userID, otpHash)
}

// DeleteMobileAccount validates and consumes the deletion OTP inside the same
// transaction that removes the account. Only mobile-auth tables are touched;
// pasiens and all clinical/registration tables are intentionally out of scope.
func (r *AuthRepository) DeleteMobileAccount(
	ctx context.Context,
	userID int64,
	otp string,
) (bool, error) {
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var accountEmail string
	if err = tx.QueryRowContext(ctx, `
		SELECT email
		FROM user_mobile
		WHERE id = ?
		AND COALESCE(is_deleted, FALSE) = FALSE
		LIMIT 1
		FOR UPDATE
	`, userID).Scan(&accountEmail); err != nil {
		return false, err
	}

	var otpID int64
	var otpHash string
	var legacyOTP string
	var attemptCount int
	if err = tx.QueryRowContext(ctx, `
		SELECT id, COALESCE(otp_hash, ''), otp_code, attempt_count
		FROM otp_account_deletion_mobile
		WHERE user_id = ?
		AND is_used = FALSE
		AND expired_at > NOW()
		AND locked_at IS NULL
		ORDER BY id DESC
		LIMIT 1
		FOR UPDATE
	`, userID).Scan(&otpID, &otpHash, &legacyOTP, &attemptCount); err != nil {
		return false, err
	}

	storedOTP := otpHash
	if storedOTP == "" {
		storedOTP = legacyOTP
	}
	if !verifyStoredOTP(storedOTP, strings.TrimSpace(otp)) {
		if _, err = tx.ExecContext(ctx, `
			UPDATE otp_account_deletion_mobile
			SET attempt_count = attempt_count + 1,
				last_attempt_at = NOW(6),
				locked_at = CASE
					WHEN attempt_count + 1 >= ? THEN NOW(6)
					ELSE locked_at
				END
			WHERE id = ?
		`, maxOTPVerificationAttempts, otpID); err != nil {
			return false, err
		}
		if err = tx.Commit(); err != nil {
			return false, err
		}
		return false, nil
	}

	if err = deleteMobileAuthArtifactsTx(ctx, tx, userID, accountEmail); err != nil {
		return false, err
	}

	result, err := tx.ExecContext(ctx, "DELETE FROM user_mobile WHERE id = ?", userID)
	if err != nil {
		return false, err
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if deleted != 1 {
		return false, sql.ErrNoRows
	}

	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func deleteMobileAuthArtifactsTx(
	ctx context.Context,
	tx *sql.Tx,
	userID int64,
	accountEmail string,
) error {
	// Explicit deletes keep the cleanup correct on legacy schemas where some
	// ON DELETE CASCADE constraints may not yet exist.
	for _, statement := range []string{
		"DELETE FROM session_user_mobile WHERE user_id = ?",
		"DELETE FROM otp_medical_record_claim_mobile WHERE user_id = ?",
		"DELETE FROM otp_password_reset_mobile WHERE user_id = ?",
		"DELETE FROM otp_user_mobile WHERE user_id = ?",
		"DELETE FROM otp_account_deletion_mobile WHERE user_id = ?",
	} {
		if _, err := tx.ExecContext(ctx, statement, userID); err != nil {
			return err
		}
	}

	// Registration OTPs and tickets are email-scoped rather than user-scoped.
	// Removing them prevents stale registration state after the account is gone.
	if _, err := tx.ExecContext(ctx,
		"DELETE FROM auth_ticket_mobile WHERE email = ?", accountEmail,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		"DELETE FROM otp_verif_email_mobile WHERE email = ?", accountEmail,
	); err != nil {
		return err
	}
	return nil
}
