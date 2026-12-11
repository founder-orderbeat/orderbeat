package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/money"
	"github.com/orderbeat/backend-api/backend/internal/units"
)

// Roadmap items 5-8 and 10: price lists, returns, partial deliveries,
// substitute reps and the Tally sales-history import.

// ---------------------------------------------------------------- price lists

// itemPrice is what a customer pays for an item: the rate per rate unit and a
// discount, from the customer's price list when the item is on it.
type itemPrice struct {
	Rate        float64
	DiscountPct float64
	PriceList   string // "" when the item's own rate applies
}

// priceFor returns the customer's price for an item.
func priceFor(ctx context.Context, tx pgx.Tx, priceList, itemID string, baseRate float64) itemPrice {
	p := itemPrice{Rate: baseRate}
	if priceList == "" {
		return p
	}
	var rate, disc float64
	if err := tx.QueryRow(ctx, `
		SELECT rate::float8, discount_pct::float8 FROM price_list_rates WHERE price_list = $1 AND item_id = $2
	`, priceList, itemID).Scan(&rate, &disc); err == nil {
		p = itemPrice{Rate: rate, DiscountPct: disc, PriceList: priceList}
	}
	return p
}

// applyDiscount takes a percentage off an amount in paise.
func applyDiscount(amount money.Paise, pct float64) money.Paise {
	if pct <= 0 {
		return amount
	}
	return amount - amount.Percent(pct)
}

type priceListRate struct {
	ItemID      string  `json:"item_id"`
	SKU         string  `json:"sku,omitempty"`
	ItemName    string  `json:"item_name,omitempty"`
	Rate        float64 `json:"rate"`
	DiscountPct float64 `json:"discount_pct"`
}

// handlePriceLists: GET /v1/price-lists -> lists with how many items and customers use them.
func (s *Server) handlePriceLists(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type listDTO struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Items       int    `json:"items"`
		Customers   int    `json:"customers"`
		Source      string `json:"source"`   // ORDERBEAT | TALLY
		Upcoming    int    `json:"upcoming"` // Tally rates whose date has not come
	}
	out := []listDTO{}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT pl.name, COALESCE(pl.description,''),
			       (SELECT count(*) FROM price_list_rates r WHERE r.price_list = pl.name),
			       (SELECT count(*) FROM parties p WHERE p.price_list = pl.name), pl.source,
			       (SELECT count(*) FROM tally_rates t WHERE t.price_list = pl.name AND NOT t.applied)
			FROM price_lists pl
			WHERE pl.company_id = $1
			ORDER BY pl.name
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var l listDTO
			if err := rows.Scan(&l.Name, &l.Description, &l.Items, &l.Customers, &l.Source, &l.Upcoming); err != nil {
				return err
			}
			out = append(out, l)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// handlePriceListRates: GET /v1/price-lists/{name}/rates
func (s *Server) handlePriceListRates(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	name := r.PathValue("name")
	out := []priceListRate{}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT r.item_id::text, si.sku, si.name, r.rate::float8, r.discount_pct::float8
			FROM price_list_rates r JOIN stock_items si ON si.id = r.item_id
			WHERE r.price_list = $1 ORDER BY si.name
		`, name)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p priceListRate
			if err := rows.Scan(&p.ItemID, &p.SKU, &p.ItemName, &p.Rate, &p.DiscountPct); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"price_list": name, "items": out})
}

// handlePutPriceList: PUT /v1/price-lists/{name} {description, rates:[{item_id|sku, rate, discount_pct}], remove:[item_id]}
// Creates the list if needed and upserts the given rates.
func (s *Server) handlePutPriceList(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	name := strings.TrimSpace(r.PathValue("name"))
	var in struct {
		Description *string         `json:"description"`
		Rates       []priceListRate `json:"rates"`
		Remove      []string        `json:"remove"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || name == "" {
		writeError(w, http.StatusBadRequest, "price list name and valid json required")
		return
	}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if err := checkOwnPriceList(r.Context(), tx, name); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO price_lists (company_id, name, description) VALUES ($1,$2,NULLIF($3,''))
			ON CONFLICT (company_id, name) DO UPDATE SET description = COALESCE($4, price_lists.description)
		`, claims.CompanyID, name, derefTrim(in.Description), in.Description); err != nil {
			return err
		}
		for _, rt := range in.Rates {
			if rt.Rate < 0 || rt.DiscountPct < 0 || rt.DiscountPct >= 100 {
				return fmt.Errorf("invalid rate or discount for %s%s", rt.SKU, rt.ItemID)
			}
			itemID := rt.ItemID
			if itemID == "" && rt.SKU != "" {
				if err := tx.QueryRow(r.Context(), `SELECT id::text FROM stock_items WHERE sku = $1`, rt.SKU).Scan(&itemID); err != nil {
					return fmt.Errorf("unknown sku %s", rt.SKU)
				}
			}
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO price_list_rates (company_id, price_list, item_id, rate, discount_pct)
				VALUES ($1,$2,$3,$4,$5)
				ON CONFLICT (company_id, price_list, item_id) DO UPDATE SET rate = EXCLUDED.rate,
				       discount_pct = EXCLUDED.discount_pct, updated_at = NOW()
			`, claims.CompanyID, name, itemID, rt.Rate, rt.DiscountPct); err != nil {
				return err
			}
		}
		if len(in.Remove) > 0 {
			if _, err := tx.Exec(r.Context(), `DELETE FROM price_list_rates WHERE price_list = $1 AND item_id::text = ANY($2)`, name, in.Remove); err != nil {
				return err
			}
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "PRICE_LIST_SAVED", "PRICE_LIST", name, map[string]any{"rates": len(in.Rates), "removed": len(in.Remove)})
	})
	if err != nil {
		var se statusError
		if errors.As(err, &se) {
			writeError(w, se.status, se.msg)
			return
		}
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"price_list": name, "status": "SAVED"})
}

// handleDeletePriceList: DELETE /v1/price-lists/{name}; customers on it fall back to item rates.
func (s *Server) handleDeletePriceList(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	name := r.PathValue("name")
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if err := checkOwnPriceList(r.Context(), tx, name); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE parties SET price_list = NULL WHERE price_list = $1`, name); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM price_lists WHERE name = $1`, name); err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "PRICE_LIST_DELETED", "PRICE_LIST", name, nil)
	})
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"price_list": name, "status": "DELETED"})
}

// ------------------------------------------------------------------- returns

// handleCreateReturn: POST /v1/returns. Records goods a shop gave back; it
// lowers the shop's usual quantity and shows in the visit brief.
func (s *Server) handleCreateReturn(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		AppSyncTxnID string      `json:"app_sync_txn_id"`
		PartyID      string      `json:"party_id"`
		ItemID       string      `json:"item_id"`
		SKU          string      `json:"sku"`
		Quantities   []units.Qty `json:"quantities"`
		QtyBase      float64     `json:"qty_base"`
		Reason       string      `json:"reason"`
		Notes        string      `json:"notes"`
		VoucherID    string      `json:"voucher_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.PartyID == "" || (in.ItemID == "" && in.SKU == "") {
		writeError(w, http.StatusBadRequest, "party_id and item_id or sku required")
		return
	}
	in.Reason = strings.ToUpper(strings.TrimSpace(in.Reason))
	switch in.Reason {
	case "DAMAGED", "EXPIRED", "UNSOLD", "WRONG_ITEM", "OTHER":
	case "":
		in.Reason = "OTHER"
	default:
		writeError(w, http.StatusBadRequest, "reason must be DAMAGED, EXPIRED, UNSOLD, WRONG_ITEM or OTHER")
		return
	}
	if in.AppSyncTxnID == "" {
		in.AppSyncTxnID = "ret-" + uuid.NewString()
	}
	id := uuid.NewString()
	httpStatus := http.StatusBadRequest
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if in.ItemID == "" {
			if err := tx.QueryRow(r.Context(), `SELECT id::text FROM stock_items WHERE sku = $1`, in.SKU).Scan(&in.ItemID); err != nil {
				return fmt.Errorf("unknown sku %s", in.SKU)
			}
		}
		qty := in.QtyBase
		if len(in.Quantities) > 0 {
			info, err := loadItemUnits(r.Context(), tx, in.ItemID)
			if err != nil {
				return err
			}
			aliases, _ := loadUnitAliases(r.Context(), tx, claims.CompanyID)
			for i := range in.Quantities {
				if n := info.Ladder.Resolve(in.Quantities[i].Unit, aliases); n != "" {
					in.Quantities[i].Unit = n
				}
			}
			if qty, err = info.Ladder.ToBase(in.Quantities); err != nil {
				return err
			}
		}
		if qty <= 0 {
			return errors.New("quantity must be more than zero")
		}
		tag, err := tx.Exec(r.Context(), `
			INSERT INTO stock_returns (id, company_id, party_id, item_id, qty_base, reason, notes, voucher_id, created_by, app_sync_txn_id)
			VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7,''),NULLIF($8,'')::uuid,$9,$10)
			ON CONFLICT (company_id, app_sync_txn_id) DO NOTHING
		`, id, claims.CompanyID, in.PartyID, in.ItemID, qty, in.Reason, in.Notes, in.VoucherID, claims.UserID, in.AppSyncTxnID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			httpStatus = http.StatusOK
			return tx.QueryRow(r.Context(), `SELECT id::text FROM stock_returns WHERE app_sync_txn_id = $1`, in.AppSyncTxnID).Scan(&id)
		}
		httpStatus = http.StatusCreated
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "RETURN_RECORDED", "STOCK_RETURN", id, map[string]any{"reason": in.Reason, "qty_base": qty})
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, httpStatus, map[string]any{"id": id, "app_sync_txn_id": in.AppSyncTxnID})
}

type returnDTO struct {
	ID         string  `json:"id"`
	ItemID     string  `json:"item_id"`
	ItemName   string  `json:"item_name"`
	QtyBase    float64 `json:"qty_base"`
	QtyText    string  `json:"qty_text"`
	Reason     string  `json:"reason"`
	Notes      string  `json:"notes"`
	ReturnedOn string  `json:"returned_on"`
}

// recentReturns lists a shop's returns in the last `days` days.
func recentReturns(ctx context.Context, tx pgx.Tx, partyID string, days int) ([]returnDTO, error) {
	rows, err := tx.Query(ctx, `
		SELECT r.id::text, r.item_id::text, si.name, r.qty_base::float8, r.reason, COALESCE(r.notes,''), r.returned_on::text
		FROM stock_returns r JOIN stock_items si ON si.id = r.item_id
		WHERE r.party_id = $1 AND r.returned_on >= CURRENT_DATE - $2::int
		ORDER BY r.returned_on DESC LIMIT 50
	`, partyID, days)
	if err != nil {
		return nil, err
	}
	out := []returnDTO{}
	for rows.Next() {
		var d returnDTO
		if err := rows.Scan(&d.ID, &d.ItemID, &d.ItemName, &d.QtyBase, &d.Reason, &d.Notes, &d.ReturnedOn); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, d)
	}
	rows.Close()
	for i := range out {
		if info, err := loadItemUnits(ctx, tx, out[i].ItemID); err == nil {
			out[i].QtyText = info.Ladder.Format(out[i].QtyBase)
		}
	}
	return out, rows.Err()
}

// handleListReturns: GET /v1/parties/{id}/returns?days=90
func (s *Server) handleListReturns(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > 730 {
		days = 90
	}
	var out []returnDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		out, err = recentReturns(r.Context(), tx, r.PathValue("id"), days)
		return err
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// ---------------------------------------------------------- partial delivery

// handleRecordDelivery: POST /v1/vouchers/{id}/delivery {lines:[{line_no, delivered_qty_base}]}
// Lines left out are taken as fully delivered when complete=true, else untouched.
func (s *Server) handleRecordDelivery(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	voucherID := r.PathValue("id")
	var in struct {
		Lines []struct {
			LineNo    int     `json:"line_no"`
			Delivered float64 `json:"delivered_qty_base"`
		} `json:"lines"`
		Complete bool `json:"complete"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	var status string
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		for _, l := range in.Lines {
			if l.Delivered < 0 {
				return errors.New("delivered quantity cannot be negative")
			}
			tag, err := tx.Exec(r.Context(), `
				UPDATE voucher_lines SET delivered_qty_base = LEAST($3, COALESCE(qty_base, $3))
				WHERE voucher_id = $1 AND line_no = $2
			`, voucherID, l.LineNo, l.Delivered)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return fmt.Errorf("line %d not found on this order", l.LineNo)
			}
		}
		if in.Complete {
			if _, err := tx.Exec(r.Context(), `
				UPDATE voucher_lines SET delivered_qty_base = COALESCE(qty_base, 0)
				WHERE voucher_id = $1 AND delivered_qty_base IS NULL
			`, voucherID); err != nil {
				return err
			}
		}
		if err := tx.QueryRow(r.Context(), `
			UPDATE vouchers SET delivery_status = (
				SELECT CASE
					WHEN bool_and(delivered_qty_base IS NOT NULL AND delivered_qty_base >= COALESCE(qty_base, 0)) THEN 'DELIVERED'
					WHEN bool_or(COALESCE(delivered_qty_base, 0) > 0) THEN 'PARTIAL'
					ELSE 'PENDING' END
				FROM voucher_lines WHERE voucher_id = $1), updated_at = NOW()
			WHERE id = $1 RETURNING delivery_status
		`, voucherID).Scan(&status); err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "DELIVERY_RECORDED", "VOUCHER", voucherID, in)
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"voucher_id": voucherID, "delivery_status": status})
}

// pendingDeliveries returns base quantities a shop ordered but has not yet
// received, per item (orders from the last 30 days).
func pendingDeliveries(ctx context.Context, tx pgx.Tx, partyID string) (map[string]float64, error) {
	rows, err := tx.Query(ctx, `
		SELECT vl.item_id::text, SUM(GREATEST(COALESCE(vl.qty_base,0) - COALESCE(vl.delivered_qty_base,0), 0))::float8
		FROM voucher_lines vl JOIN vouchers v ON v.id = vl.voucher_id
		WHERE v.party_id = $1 AND v.voucher_type = 'SALES_ORDER' AND v.delivery_status IN ('PENDING','PARTIAL')
		  AND v.workflow_state NOT IN ('CANCELLED','REJECTED') AND v.voucher_date >= CURRENT_DATE - 30
		GROUP BY vl.item_id
	`, partyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var id string
		var q float64
		if err := rows.Scan(&id, &q); err != nil {
			return nil, err
		}
		if q > 0 {
			out[id] = q
		}
	}
	return out, rows.Err()
}

// ------------------------------------------------------------ substitute reps

// handleCreateSubstitution: POST /v1/substitutions {absent_user_id, substitute_user_id, from_date, to_date}
func (s *Server) handleCreateSubstitution(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		AbsentUserID     string `json:"absent_user_id"`
		SubstituteUserID string `json:"substitute_user_id"`
		FromDate         string `json:"from_date"`
		ToDate           string `json:"to_date"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.AbsentUserID == "" || in.SubstituteUserID == "" || in.FromDate == "" {
		writeError(w, http.StatusBadRequest, "absent_user_id, substitute_user_id and from_date required")
		return
	}
	if in.ToDate == "" {
		in.ToDate = in.FromDate
	}
	id := uuid.NewString()
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO rep_substitutions (id, company_id, absent_user_id, substitute_user_id, from_date, to_date, created_by)
			VALUES ($1,$2,$3,$4,$5::date,$6::date,$7)
		`, id, claims.CompanyID, in.AbsentUserID, in.SubstituteUserID, in.FromDate, in.ToDate, claims.UserID); err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "SUBSTITUTE_SET", "USER", in.AbsentUserID, in)
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

// handleListSubstitutions: GET /v1/substitutions (current and upcoming).
func (s *Server) handleListSubstitutions(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type subDTO struct {
		ID             string `json:"id"`
		AbsentUserID   string `json:"absent_user_id"`
		AbsentName     string `json:"absent_name"`
		SubstituteID   string `json:"substitute_user_id"`
		SubstituteName string `json:"substitute_name"`
		FromDate       string `json:"from_date"`
		ToDate         string `json:"to_date"`
	}
	out := []subDTO{}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT s.id::text, s.absent_user_id::text, a.full_name, s.substitute_user_id::text, b.full_name,
			       s.from_date::text, s.to_date::text
			FROM rep_substitutions s JOIN users a ON a.id = s.absent_user_id JOIN users b ON b.id = s.substitute_user_id
			WHERE s.company_id = $1 AND s.to_date >= CURRENT_DATE ORDER BY s.from_date
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d subDTO
			if err := rows.Scan(&d.ID, &d.AbsentUserID, &d.AbsentName, &d.SubstituteID, &d.SubstituteName, &d.FromDate, &d.ToDate); err != nil {
				return err
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// handleDeleteSubstitution: DELETE /v1/substitutions/{id}
func (s *Server) handleDeleteSubstitution(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	id := r.PathValue("id")
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `DELETE FROM rep_substitutions WHERE id = $1`, id)
		return err
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "DELETED"})
}

// coveredReps returns the reps whose beats userID works on a date: themselves
// plus anyone they stand in for.
func coveredReps(ctx context.Context, tx pgx.Tx, userID string, day time.Time) ([]string, error) {
	out := []string{userID}
	rows, err := tx.Query(ctx, `
		SELECT absent_user_id::text FROM rep_substitutions
		WHERE substitute_user_id = $1 AND $2::date BETWEEN from_date AND to_date
	`, userID, day.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// partyOwnerRep is the rep whose beat the shop is on (route, else territory).
func partyOwnerRep(ctx context.Context, tx pgx.Tx, partyID string) string {
	var owner string
	_ = tx.QueryRow(ctx, `
		SELECT COALESCE(
			(SELECT r.rep_user_id::text FROM route_stops rs JOIN routes r ON r.id = rs.route_id
			 WHERE rs.party_id = $1 AND r.is_active AND r.rep_user_id IS NOT NULL ORDER BY rs.updated_at DESC LIMIT 1),
			(SELECT t.assigned_rep_id::text FROM parties p JOIN territories t
			   ON t.area_name = p.area_name AND t.city_name = p.city_name
			 WHERE p.id = $1 AND t.assigned_rep_id IS NOT NULL LIMIT 1),
			'')
	`, partyID).Scan(&owner)
	return owner
}

// creditedRep decides who an order counts for: the shop's own rep when the
// person taking it is standing in for them today, otherwise the order taker.
func creditedRep(ctx context.Context, tx pgx.Tx, takerID, partyID string, day time.Time) string {
	owner := partyOwnerRep(ctx, tx, partyID)
	if owner == "" || owner == takerID {
		return takerID
	}
	reps, err := coveredReps(ctx, tx, takerID, day)
	if err != nil {
		return takerID
	}
	for _, id := range reps {
		if id == owner {
			return owner
		}
	}
	return takerID
}

// ------------------------------------------------------- sales history import

// handleRequestHistoryImport: POST /v1/sync/history-import {months} asks the
// agent to read that many months of Tally sales invoices.
func (s *Server) handleRequestHistoryImport(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		Months int `json:"months"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	if in.Months <= 0 {
		in.Months = 12
	}
	if in.Months > 24 {
		in.Months = 24
	}
	from := time.Now().AddDate(0, -in.Months, 0).Format("2006-01-02")
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `
			UPDATE company_policies SET history_import_from = $2::date, history_import_status = 'REQUESTED',
			       history_import_note = NULL, history_imported_through = NULL
			WHERE company_id = $1
		`, claims.CompanyID, from); err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "HISTORY_IMPORT_REQUESTED", "COMPANY", claims.CompanyID, in)
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "status": "REQUESTED"})
}

// handleHistoryImportStatus: GET /v1/sync/history-import
func (s *Server) handleHistoryImportStatus(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var from, status, note, through string
	var rows int
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_ = tx.QueryRow(r.Context(), `SELECT count(*) FROM sales_history WHERE sales_history.company_id = $1`, claims.CompanyID).Scan(&rows)
		return tx.QueryRow(r.Context(), `
			SELECT COALESCE(history_import_from::text,''), COALESCE(history_import_status,''),
			       COALESCE(history_import_note,''), COALESCE(history_imported_through::text,'')
			FROM company_policies WHERE company_id = $1
		`, claims.CompanyID).Scan(&from, &status, &note, &through)
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "status": status, "note": note, "through": through, "lines": rows})
}

// historyImportRequest is sent to the agent in its sync config.
func historyImportRequest(ctx context.Context, tx pgx.Tx, companyID string) map[string]string {
	var from, through, status string
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(history_import_from::text,''), COALESCE(history_imported_through::text,''), COALESCE(history_import_status,'')
		FROM company_policies WHERE company_id = $1
	`, companyID).Scan(&from, &through, &status); err != nil || from == "" || (status != "REQUESTED" && status != "RUNNING") {
		return nil
	}
	if through != "" {
		from = through // resume after the last finished chunk
	}
	return map[string]string{"from": from, "to": time.Now().Format("2006-01-02")}
}

// handleIngestHistory: POST /v1/sync/history (agent). Rows of Tally sales
// invoices; done=true closes the import.
func (s *Server) handleIngestHistory(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CompanyID string `json:"company_id"`
		Through   string `json:"through"`
		Done      bool   `json:"done"`
		Error     string `json:"error"`
		Rows      []struct {
			Key       string  `json:"key"`
			LineNo    int     `json:"line_no"`
			Date      string  `json:"date"`
			PartyName string  `json:"party_name"`
			ItemName  string  `json:"item_name"`
			Qty       string  `json:"qty"`
			Amount    float64 `json:"amount"`
		} `json:"rows"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	companyID, ok := s.resolveAgentCompany(r, in.CompanyID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return
	}
	stored := 0
	err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		partyIDs := map[string]string{}
		itemIDs := map[string]string{}
		ladders := map[string]units.Ladder{}
		lookup := func(table, name string, cache map[string]string) string {
			key := strings.ToLower(strings.TrimSpace(name))
			if id, ok := cache[key]; ok {
				return id
			}
			var id string
			_ = tx.QueryRow(r.Context(), `
				SELECT id::text FROM `+table+` WHERE lower(COALESCE(tally_name, name)) = $1 OR lower(name) = $1 LIMIT 1
			`, key).Scan(&id)
			cache[key] = id
			return id
		}
		for _, row := range in.Rows {
			if row.Key == "" || row.Date == "" {
				continue
			}
			partyID := lookup("parties", row.PartyName, partyIDs)
			itemID := lookup("stock_items", row.ItemName, itemIDs)
			qty := 0.0
			if itemID != "" {
				l, ok := ladders[itemID]
				if !ok {
					if info, err := loadItemUnits(r.Context(), tx, itemID); err == nil {
						l = info.Ladder
						ladders[itemID] = l
					}
				}
				qty = l.ParseQtyText(row.Qty)
			}
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO sales_history (company_id, tally_voucher_key, line_no, voucher_date, party_id, item_id, party_name, item_name, qty_base, amount)
				VALUES ($1,$2,$3,$4::date,NULLIF($5,'')::uuid,NULLIF($6,'')::uuid,$7,$8,$9,$10)
				ON CONFLICT (company_id, tally_voucher_key, line_no) DO UPDATE SET
					voucher_date = EXCLUDED.voucher_date, party_id = EXCLUDED.party_id, item_id = EXCLUDED.item_id,
					qty_base = EXCLUDED.qty_base, amount = EXCLUDED.amount, imported_at = NOW()
			`, companyID, row.Key, row.LineNo, row.Date, partyID, itemID, row.PartyName, row.ItemName, qty, row.Amount); err != nil {
				return err
			}
			stored++
		}
		status := "RUNNING"
		if in.Done {
			status = "DONE"
		}
		if in.Error != "" {
			status = "FAILED"
		}
		_, err := tx.Exec(r.Context(), `
			UPDATE company_policies SET history_import_status = $2,
			       history_imported_through = COALESCE(NULLIF($3,'')::date, history_imported_through),
			       history_import_note = NULLIF($4,'')
			WHERE company_id = $1
		`, companyID, status, in.Through, in.Error)
		return err
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stored": stored})
}
