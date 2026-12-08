// Package tdlver compares versions of the TallyPrime add-on (.tcp) so OrderBeat
// can hold sync until an admin installs the latest build.
package tdlver

import (
	"strconv"
	"strings"
)

// Compare returns -1, 0 or 1 as a is older than, equal to or newer than b.
// Versions are dotted numbers ("13.28.0"); a leading "v" and any "-suffix"
// are ignored, and missing parts count as zero.
func Compare(a, b string) int {
	pa, pb := parts(a), parts(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
	}
	return 0
}

func parts(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(strings.ToLower(v)), "v")
	if i := strings.IndexAny(v, "-+ "); i >= 0 {
		v = v[:i]
	}
	if v == "" {
		return nil
	}
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			n = 0
		}
		out = append(out, n)
	}
	return out
}

// Gate decides whether an add-on at version have may sync when latest is the
// newest build assigned to the company ("" when none is assigned). It returns
// a reason to show in Tally when sync must wait for an upgrade.
func Gate(have, latest string) (blocked bool, reason string) {
	have, latest = strings.TrimSpace(have), strings.TrimSpace(latest)
	if have == "" {
		return true, "This OrderBeat add-on does not report its version. Ask your admin to install the latest OrderBeat .tcp."
	}
	if latest != "" && Compare(have, latest) < 0 {
		return true, "OrderBeat add-on v" + latest + " is available and this Tally has v" + have + ". Sync is paused until your admin installs the new .tcp."
	}
	return false, ""
}
