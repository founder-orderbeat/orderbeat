package main

import (
	"strings"
	"testing"
	"time"
)

func TestTallyPeriod(t *testing.T) {
	d := func(s string) time.Time { v, _ := time.ParseInLocation("2006-01-02", s, time.Local); return v }
	for _, c := range []struct{ now, books, from string }{
		{"2026-12-13", "", "2025-04-01"},
		{"2026-12-13", "2026-04-01", "2026-04-01"}, // books began this year
		{"2027-02-10", "2020-04-01", "2025-04-01"}, // before April: last year is 2025-26
		{"2026-12-13", "2027-04-01", "2026-12-13"}, // books in the future
	} {
		var books time.Time
		if c.books != "" {
			books = d(c.books)
		}
		from, to := tallyPeriod(d(c.now), books)
		if !from.Equal(d(c.from)) || !to.Equal(d(c.now)) {
			t.Errorf("%s books %s: %s..%s, want from %s", c.now, c.books, from.Format("2006-01-02"), to.Format("2006-01-02"), c.from)
		}
	}
}

func TestWithPeriod(t *testing.T) {
	booksFromSeen["Test-Sync"] = time.Date(2026, 4, 1, 0, 0, 0, 0, time.Local)
	cfg := Config{CompanyName: "Test-Sync"}
	got := withPeriod(cfg, buildFiguresXML("X", "Ledger", "", "Test-Sync"))
	if !strings.Contains(got, `</SVCURRENTCOMPANY><SVFROMDATE TYPE="Date">1-Apr-2026</SVFROMDATE><SVTODATE TYPE="Date">`) {
		t.Errorf("no period: %s", got)
	}
	dated := `<TALLYREQUEST>Export</TALLYREQUEST><SVCURRENTCOMPANY>Test-Sync</SVCURRENTCOMPANY><SVFROMDATE>20250101</SVFROMDATE>`
	if withPeriod(cfg, dated) != dated {
		t.Error("an export with its own dates must keep them")
	}
	imp := `<TALLYREQUEST>Import Data</TALLYREQUEST><SVCURRENTCOMPANY>Test-Sync</SVCURRENTCOMPANY>`
	if withPeriod(cfg, imp) != imp {
		t.Error("imports need no period")
	}
}

func TestParseBooksFrom(t *testing.T) {
	raw := []byte(`<COLLECTION><COMPANY NAME="Saleson &amp; Tally_integration"><BOOKSFROM TYPE="Date">20250401</BOOKSFROM></COMPANY><COMPANY NAME="Test-Sync"><BOOKSFROM TYPE="Date">20260401</BOOKSFROM></COMPANY></COLLECTION>`)
	if got := parseBooksFrom(raw, "Test-Sync"); got.Format("2006-01-02") != "2026-04-01" {
		t.Errorf("Test-Sync: %v", got)
	}
	if got := parseBooksFrom(raw, "Saleson & Tally_integration"); got.Format("2006-01-02") != "2025-04-01" {
		t.Errorf("escaped name: %v", got)
	}
}

func TestServerPeriod(t *testing.T) {
	defer func() { serverFrom, serverTo = time.Time{}, time.Time{} }()
	booksFromSeen["Old Co"] = time.Date(2019, 4, 1, 0, 0, 0, 0, time.Local)
	booksFromSeen["Test-Sync"] = time.Date(2026, 4, 1, 0, 0, 0, 0, time.Local)
	setServerPeriod("1-Apr-2025", "13-Dec-2026")
	if got := withPeriod(Config{CompanyName: "Old Co"}, buildFiguresXML("X", "Ledger", "", "Old Co")); !strings.Contains(got, `<SVFROMDATE TYPE="Date">1-Apr-2025</SVFROMDATE><SVTODATE TYPE="Date">13-Dec-2026</SVTODATE>`) {
		t.Errorf("OrderBeat's period: %s", got)
	}
	if got := withPeriod(Config{CompanyName: "Test-Sync"}, buildFiguresXML("X", "Ledger", "", "Test-Sync")); !strings.Contains(got, `<SVFROMDATE TYPE="Date">1-Apr-2026</SVFROMDATE><SVTODATE TYPE="Date">13-Dec-2026</SVTODATE>`) {
		t.Errorf("books begin later: %s", got)
	}
	setServerPeriod("garbage", "13-Dec-2026") // ignored: the last good one stays
	if serverFrom.Format("2006-01-02") != "2025-04-01" {
		t.Errorf("bad period taken: %v", serverFrom)
	}
}
