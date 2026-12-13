package main

import (
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Tally answers an export for the period it has loaded, which can be a past
// year (or another company's): then this year's invoices, receipts and orders
// are missing and balances stop at that year's end. Every export that sets no
// dates is given the period OrderBeat sends with the settings (read_from,
// read_to), started later if the books begin later. Until OrderBeat has
// answered: from the start of last financial year to today.

var (
	booksFromMu   sync.Mutex
	booksFromSeen = map[string]time.Time{} // company name -> books from
	serverFrom    time.Time                // OrderBeat's period, when it sent one
	serverTo      time.Time
)

// setServerPeriod keeps the period OrderBeat sent ("1-Apr-2025").
func setServerPeriod(from, to string) {
	f, errF := time.ParseInLocation("2-Jan-2006", strings.TrimSpace(from), time.Local)
	t, errT := time.ParseInLocation("2-Jan-2006", strings.TrimSpace(to), time.Local)
	if errF != nil || errT != nil || t.Before(f) {
		return
	}
	booksFromMu.Lock()
	serverFrom, serverTo = f, t
	booksFromMu.Unlock()
}

var svCompanyRe = regexp.MustCompile(`</SVCURRENTCOMPANY>`)

// withPeriod adds SVFROMDATE/SVTODATE to an export that has none.
func withPeriod(cfg Config, body string) string {
	if !strings.Contains(body, "<TALLYREQUEST>Export") || strings.Contains(body, "<SVFROMDATE") ||
		strings.Count(body, "</SVCURRENTCOMPANY>") != 1 || cfg.CompanyName == "" {
		return body
	}
	booksFromMu.Lock()
	sf, st := serverFrom, serverTo
	booksFromMu.Unlock()
	from, to := tallyPeriod(time.Now(), booksFrom(cfg))
	if !sf.IsZero() {
		from, to = sf, st
		if b := booksFrom(cfg); !b.IsZero() && b.After(from) && !b.After(to) {
			from = b
		}
	}
	dates := fmt.Sprintf(`</SVCURRENTCOMPANY><SVFROMDATE TYPE="Date">%s</SVFROMDATE><SVTODATE TYPE="Date">%s</SVTODATE>`,
		from.Format("2-Jan-2006"), to.Format("2-Jan-2006"))
	return svCompanyRe.ReplaceAllLiteralString(body, dates)
}

// tallyPeriod: 1 April of last financial year (not before the books begin)
// to today.
func tallyPeriod(now, books time.Time) (time.Time, time.Time) {
	y := now.Year() - 1
	if now.Month() < time.April {
		y--
	}
	from := time.Date(y, time.April, 1, 0, 0, 0, 0, time.Local)
	if !books.IsZero() && books.After(from) {
		from = books
	}
	if from.After(now) {
		from = now
	}
	return from, now
}

// booksFrom reads, once per company, when its books begin.
func booksFrom(cfg Config) time.Time {
	booksFromMu.Lock()
	t, ok := booksFromSeen[cfg.CompanyName]
	booksFromMu.Unlock()
	if ok {
		return t
	}
	raw, err := postTallyXML(cfg, fmt.Sprintf(`<ENVELOPE><HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>OrderBeatBooks</ID></HEADER><BODY><DESC><STATICVARIABLES><SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT></STATICVARIABLES><TDL><TDLMESSAGE><COLLECTION NAME="OrderBeatBooks"><TYPE>Company</TYPE><FETCH>NAME,BOOKSFROM</FETCH></COLLECTION></TDLMESSAGE></TDL></DESC></BODY></ENVELOPE>`))
	if err != nil {
		log.Printf("[AGENT_LAN] reading when the books begin: %v", err)
		return time.Time{} // try again next time
	}
	t = parseBooksFrom(raw, cfg.CompanyName)
	booksFromMu.Lock()
	booksFromSeen[cfg.CompanyName] = t
	booksFromMu.Unlock()
	return t
}

var companyBooksRe = regexp.MustCompile(`(?s)<COMPANY NAME="([^"]*)"[^>]*>.*?<BOOKSFROM[^>]*>(\d{8})</BOOKSFROM>`)

func parseBooksFrom(raw []byte, company string) time.Time {
	for _, m := range companyBooksRe.FindAllSubmatch(raw, -1) {
		if strings.EqualFold(xmlUnescape(string(m[1])), company) {
			if t, err := time.ParseInLocation("20060102", string(m[2]), time.Local); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}

func xmlUnescape(s string) string {
	return strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&apos;", "'").Replace(s)
}
