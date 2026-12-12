package main

import (
	"math"
	"strconv"
)

// A company may keep a sales and a tax ledger for each GST rate ("Sales @5%",
// "OUTPUT CGST 2.5%"). Those are mapped as "<key>_<rate>", the rate being the
// item's full GST rate: cgst_ledger_5 is the CGST ledger for 5% items. A rate
// with no ledger of its own uses the plain key.

// rateKey is how a GST rate is written in a mapping key: "5", "18", "0.25".
func rateKey(rate float64) string {
	return strconv.FormatFloat(math.Round(rate*100)/100, 'f', -1, 64)
}

// ledgerFor is the ledger mapped for this GST rate, else the general one.
func ledgerFor(lm map[string]string, key string, rate float64, fallback string) string {
	if v := resolveLedgerMapping(lm, key+"_"+rateKey(rate), ""); v != "" {
		return v
	}
	return resolveLedgerMapping(lm, key, fallback)
}

type ledgerPost struct {
	ledger string
	amount float64
}

// splitByRate shares a voucher total among the ledgers mapped for its lines'
// GST rates, in the order first met. The total is kept to the paisa: rounding
// differences go to the last ledger.
func splitByRate(lm map[string]string, key, fallback string, total float64, lines []OutboxLine, amount func(OutboxLine) float64) []ledgerPost {
	if total <= 0 {
		return nil
	}
	var out []ledgerPost
	at := map[string]int{}
	for _, l := range lines {
		a := amount(l)
		if a <= 0 {
			continue
		}
		name := ledgerFor(lm, key, l.GSTRate, fallback)
		i, ok := at[name]
		if !ok {
			i, at[name] = len(out), len(out)
			out = append(out, ledgerPost{ledger: name})
		}
		out[i].amount += a
	}
	if len(out) == 0 {
		return []ledgerPost{{resolveLedgerMapping(lm, key, fallback), total}}
	}
	sum := 0.0
	for i := range out[:len(out)-1] {
		out[i].amount = math.Round(out[i].amount*100) / 100
		sum += out[i].amount
	}
	out[len(out)-1].amount = math.Round((total-sum)*100) / 100
	return out
}
