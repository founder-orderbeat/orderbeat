package main

import "strings"

// tallyUnit is a unit name, or nothing where Tally says "Not Applicable": an
// item kept without a unit.
func tallyUnit(s string) string {
	s = strings.TrimSpace(strings.Trim(s, "\x04 "))
	if strings.EqualFold(s, "Not Applicable") {
		return ""
	}
	return s
}
