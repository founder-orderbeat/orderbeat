package db

import (
	"testing"
	"time"
)

func TestFinancialYearIndia(t *testing.T) {
	ist, _ := time.LoadLocation("Asia/Kolkata")
	cases := map[string]string{
		"2026-03-31T23:59:00": "25-26",
		"2026-04-01T00:00:00": "26-27",
		"2026-12-08T10:00:00": "26-27",
		"2099-04-01T00:00:00": "99-00",
	}
	for in, want := range cases {
		tm, _ := time.ParseInLocation("2006-01-02T15:04:05", in, ist)
		if got := FinancialYear(tm); got != want {
			t.Errorf("FinancialYear(%s) = %s, want %s", in, got, want)
		}
	}
}
