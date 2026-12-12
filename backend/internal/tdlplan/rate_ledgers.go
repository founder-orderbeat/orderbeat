package tdlplan

import (
	"math"
	"strconv"
)

// Per-rate ledgers, as the LAN agent maps them: "<key>_<rate>" (cgst_ledger_5
// is the CGST ledger for 5% items), else the plain key.

func rateKey(rate float64) string {
	return strconv.FormatFloat(math.Round(rate*100)/100, 'f', -1, 64)
}

func ledgerFor(lm map[string]string, key string, rate float64, fallback string) string {
	if v := mapping(lm, key+"_"+rateKey(rate), ""); v != "" {
		return v
	}
	return mapping(lm, key, fallback)
}

type ledgerPost struct {
	ledger string
	amount float64
}

// splitByRate shares a voucher total among its lines' per-rate ledgers, in the
// order first met, keeping the total to the paisa.
func splitByRate(lm map[string]string, key, fallback string, total float64, lines []Line, amount func(Line) float64) []ledgerPost {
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
		return []ledgerPost{{mapping(lm, key, fallback), total}}
	}
	sum := 0.0
	for i := range out[:len(out)-1] {
		out[i].amount = round2(out[i].amount)
		sum += out[i].amount
	}
	out[len(out)-1].amount = round2(total - sum)
	return out
}
