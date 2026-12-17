package ormx

import (
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestSQLiteDSNWithBusyTimeout(t *testing.T) {
	cases := []struct {
		name string
		dsn  string
		want string
	}{
		{name: "plain path", dsn: "data/n9e.sqlite", want: "data/n9e.sqlite?_pragma=busy_timeout(2000)"},
		{name: "existing query", dsn: "file:data/n9e.sqlite?cache=shared", want: "file:data/n9e.sqlite?cache=shared&_pragma=busy_timeout(2000)"},
		{name: "keep configured timeout", dsn: "data/n9e.sqlite?_pragma=busy_timeout(8000)", want: "data/n9e.sqlite?_pragma=busy_timeout(8000)"},
		{name: "keep existing timeout alias", dsn: "data/n9e.sqlite?_timeout=4000", want: "data/n9e.sqlite?_timeout=4000"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sqliteDSNWithBusyTimeout(tc.dsn)
			if got != tc.want {
				t.Fatalf("sqliteDSNWithBusyTimeout()=%q, want %q", got, tc.want)
			}
		})
	}
}

func TestSQLiteBusyTimeoutAppliedOnConnection(t *testing.T) {
	dsn := sqliteDSNWithBusyTimeout(filepath.Join(t.TempDir(), "busy.db"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql db: %v", err)
	}
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(1)
	var timeout int
	if err := db.Raw("PRAGMA busy_timeout").Scan(&timeout).Error; err != nil {
		t.Fatalf("read busy_timeout: %v", err)
	}
	if timeout != 2000 {
		t.Fatalf("busy_timeout=%d, want 2000", timeout)
	}
}
