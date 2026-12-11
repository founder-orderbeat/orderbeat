package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
)

// GST providers: companies licensed to pass invoices to the government's
// portal. To add another, implement einvoiceProvider and choose it in
// newEinvoiceProvider.

type irnResult struct{ IRN, AckNo, AckDate, SignedQR string }

type ewayBillResult struct{ No, Date, ValidTill string }

// einvoiceProvider's errors are statusErrors, in words for the person asking.
type einvoiceProvider interface {
	Generate(ctx context.Context, doc inv01) (irnResult, error)
	Cancel(ctx context.Context, irn, reason, remarks string) error
	EwayBill(ctx context.Context, irn string, e ewayBillRequest) (ewayBillResult, error)
}

const einvoiceProviderName = "ClearTax"

func newEinvoiceProvider(mode, token, gstin string) einvoiceProvider {
	base := "https://api-sandbox.clear.in"
	if mode == einvoiceLive {
		base = "https://api.clear.in"
	}
	if v := os.Getenv("EINVOICE_API_URL"); v != "" { // tests
		base = v
	}
	return clearTax{base: strings.TrimRight(base, "/"), token: token, gstin: gstin}
}

// clearTax is ClearTax's e-invoicing API with the government's own file format:
// https://docs.cleartax.in/cleartax-docs/e-invoicing-api/e-invoicing-api-reference/govt-compatible-apis
type clearTax struct{ base, token, gstin string }

var einvoiceHTTP = &http.Client{
	Timeout: 40 * time.Second,
	// The token must not follow a redirect to somewhere else.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (c clearTax) post(ctx context.Context, path string, body any) (map[string]any, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	// Asked for even if the person closes the page: the portal may have acted.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-cleartax-auth-token", c.token)
	req.Header.Set("x-cleartax-product", "EInvoice")
	req.Header.Set("gstin", c.gstin)
	resp, err := einvoiceHTTP.Do(req)
	if err != nil {
		slog.Warn("einvoice provider", "path", path, "error", err)
		return nil, statusError{http.StatusBadGateway, "could not reach the GST provider. Try again: nothing is done twice"}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, statusError{http.StatusBadGateway, "the GST provider refused the token: an admin can enter a new one under Invoice settings"}
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 4<<20))
	dec.UseNumber() // acknowledgement numbers are longer than a float holds
	out := map[string]any{}
	if err := dec.Decode(&out); err != nil {
		slog.Warn("einvoice provider answer", "path", path, "status", resp.StatusCode, "error", err)
		return nil, statusError{http.StatusBadGateway, fmt.Sprintf("the GST provider gave an answer OrderBeat cannot read (%d)", resp.StatusCode)}
	}
	if msgs := providerErrors(out, 0); text(out, "Success") != "Y" {
		if len(msgs) == 0 {
			msgs = []string{fmt.Sprintf("no reason given (%d)", resp.StatusCode)}
		}
		return nil, statusError{http.StatusUnprocessableEntity, "The GST portal refused it: " + clip(strings.Join(msgs, "; "), 600)}
	}
	return out, nil
}

func text(m map[string]any, key string) string {
	switch v := m[key].(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	default:
		return fmt.Sprint(v)
	}
}

// providerErrors finds the reasons in an answer, wherever they are put.
func providerErrors(v any, depth int) (out []string) {
	if depth > 5 {
		return nil
	}
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			out = append(out, providerErrors(e, depth+1)...)
		}
	case map[string]any:
		for _, k := range []string{"error_message", "ErrorMessage"} {
			if msg := text(x, k); msg != "" {
				if code := text(x, "error_code"); code != "" {
					msg += " (" + code + ")"
				}
				out = append(out, msg)
			}
		}
		for _, k := range []string{"ErrorDetails", "errors", "error_details"} {
			out = append(out, providerErrors(x[k], depth+1)...)
		}
	}
	return out
}

func (c clearTax) Generate(ctx context.Context, doc inv01) (irnResult, error) {
	m, err := c.post(ctx, "/einv/v1/govt/api/Invoice/", doc)
	if err != nil {
		return irnResult{}, err
	}
	res := irnResult{IRN: text(m, "Irn"), AckNo: text(m, "AckNo"), AckDate: text(m, "AckDt"), SignedQR: text(m, "SignedQRCode")}
	if len(res.IRN) != 64 || len(res.SignedQR) > 2900 {
		return res, statusError{http.StatusBadGateway, "the GST provider's answer has no proper IRN"}
	}
	return res, nil
}

func (c clearTax) Cancel(ctx context.Context, irn, reason, remarks string) error {
	_, err := c.post(ctx, "/einv/v1/govt/api/Cancel", map[string]any{"irn": irn, "CnlRsn": reason, "CnlRem": remarks})
	return err
}

func (c clearTax) EwayBill(ctx context.Context, irn string, e ewayBillRequest) (ewayBillResult, error) {
	body := map[string]any{"Irn": irn, "Distance": e.Distance, "TransMode": e.Mode}
	set := func(k, v string) {
		if v != "" {
			body[k] = v
		}
	}
	set("TransId", e.TransporterID)
	set("TransName", e.Transporter)
	set("TransDocNo", e.DocNo)
	set("TransDocDt", gstDate(e.DocDate))
	if e.Vehicle != "" {
		set("VehNo", e.Vehicle)
		set("VehType", "R")
	}
	m, err := c.post(ctx, "/einv/v1/govt/api/einvewb/ewaybill", body)
	if err != nil {
		return ewayBillResult{}, err
	}
	res := ewayBillResult{No: text(m, "EwbNo"), Date: text(m, "EwbDt"), ValidTill: text(m, "EwbValidTill")}
	if res.No == "" {
		return res, statusError{http.StatusBadGateway, "the GST provider's answer has no e-way bill number"}
	}
	return res, nil
}
