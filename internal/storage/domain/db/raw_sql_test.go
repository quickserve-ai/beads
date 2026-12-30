package db

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// Query reads the first result set and closes the rows with another one
// pending. go-sql-driver/mysql returns the error of an unread result from that
// Close, so Query must pass it on.
func TestRawSQLQueryReturnsTheCloseErrorWithAResultSetPending(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	failure := errors.New("table not found: missing_table")
	mock.ExpectQuery("CALL p").WillReturnRows(
		sqlmock.NewRows([]string{"n"}).AddRow(1).CloseError(failure),
		sqlmock.NewRows([]string{"never_read"}),
	)

	result, err := NewRawSQLRepository(db).Query(context.Background(), "CALL p()")
	if !errors.Is(err, failure) {
		t.Fatalf("Query = %v, %v; want the error %q", result, err, failure)
	}
}
