package repository

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestRadiologyResultsUsesVerifiedPatientNumberAndPlainPACSReport(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewMobilePatientRepository(db)

	mock.ExpectQuery(`FROM user_mobile u INNER JOIN pasiens p ON p.id = u.patient_id WHERE u.id = \? AND u.patient_id = \?`).
		WithArgs(int64(3), int64(8)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "no_rm", "nama", "kelamin", "tmplahir", "tgllahir", "alamat", "nohp", "golda"}).
			AddRow(8, "00000123", "", "", "", "", "", "", ""))
	mock.ExpectQuery(`pe\.expertise, .+ FROM pacs_expertise pe WHERE CAST\(CONVERT\(pe.no_rm USING utf8mb4\) AS BINARY\) = CAST\(CONVERT\(\? USING utf8mb4\) AS BINARY\)`).
		WithArgs("00000123", 20).
		WillReturnRows(sqlmock.NewRows([]string{"id", "acc_number", "tanggal_ekspertise", "expertise", "result_created_at"}).
			AddRow(41, "PAC-41", "2026-11-28", "<p>Temuan: <strong>A &amp; B</strong></p><div>Kesan:<br />Ukuran &lt;5&nbsp;mm</div><style>hidden</style>", "2026-11-28 10:00").
			AddRow(40, "PAC-40", "2026-11-27", "<div><br>&nbsp;</div>", "2026-11-27 10:00"))

	got, err := repo.RadiologyResults(context.Background(), 3, 8, 20)
	if err != nil {
		t.Fatal(err)
	}
	want := []MobilePatientRadiologyResult{{
		ID:              41,
		DocumentNumber:  "PAC-41",
		ResultDate:      "2026-11-28",
		ResultCreatedAt: "2026-11-28 10:00",
		Expertise:       "Temuan: A & B\nKesan:\nUkuran <5 mm",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRadiologyResultsRejectsUnlinkedPatient(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewMobilePatientRepository(db)

	mock.ExpectQuery(`FROM user_mobile u INNER JOIN pasiens p ON p.id = u.patient_id WHERE u.id = \? AND u.patient_id = \?`).
		WithArgs(int64(3), int64(9)).
		WillReturnError(sql.ErrNoRows)
	_, err = repo.RadiologyResults(context.Background(), 3, 9, 20)
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("got %v, want sql.ErrNoRows without fetching PACS results", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
