package models

import "testing"

func TestIsSQLiteBusyError(t *testing.T) {
	cases := []struct {
		message string
		want    bool
	}{
		{message: "database is locked (5) (SQLITE_BUSY)", want: true},
		{message: "database table is locked (6) (SQLITE_LOCKED)", want: true},
		{message: "no such table: categraf_agent", want: false},
		{message: "record not found", want: false},
	}
	for _, tc := range cases {
		if got := IsSQLiteBusyError(testError(tc.message)); got != tc.want {
			t.Errorf("IsSQLiteBusyError(%q)=%v, want %v", tc.message, got, tc.want)
		}
	}
}

type testError string

func (e testError) Error() string { return string(e) }
