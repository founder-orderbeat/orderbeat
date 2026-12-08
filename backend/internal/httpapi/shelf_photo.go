package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/ai"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/search"
)

// handleShelfPhoto: POST /v1/ai/shelf-photo {party_id, photo_key} (item 34).
// A vision model looks at the shop's shelf and says which of the company's
// products look empty or low; names are matched to the catalogue and only
// matched products are suggested. Costs 2 AI credits per photo.
func (s *Server) handleShelfPhoto(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		PartyID  string `json:"party_id"`
		PhotoKey string `json:"photo_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.PhotoKey == "" {
		writeError(w, http.StatusBadRequest, "photo_key required (upload the photo first)")
		return
	}
	vp, ok := s.AI.Provider().(ai.VisionProvider)
	if !ok {
		writeError(w, http.StatusNotImplemented, "shelf photos need an AI provider that can read images (Anthropic); ask your admin")
		return
	}
	var img ai.Image
	var contentType string
	var names []string
	var docs []search.Doc
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `SELECT content_type FROM media_objects WHERE object_key = $1`, in.PhotoKey).Scan(&contentType); err != nil {
			return errors.New("photo not found")
		}
		rows, err := tx.Query(r.Context(), `SELECT id::text, name FROM stock_items
			WHERE stock_items.company_id = $1
			ORDER BY name`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, n string
			if rows.Scan(&id, &n) == nil {
				names = append(names, n)
				docs = append(docs, search.Doc{ID: id, Names: []string{n}})
			}
		}
		return rows.Err()
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	if u, err := s.Media.SignedURL(r.Context(), in.PhotoKey); err == nil && u != "" {
		img.URL = u
	} else if rc, err := s.Media.Open(r.Context(), in.PhotoKey); err == nil {
		b, _ := io.ReadAll(io.LimitReader(rc, 8<<20))
		rc.Close()
		img.Base64, img.MediaType = base64.StdEncoding.EncodeToString(b), contentType
	} else {
		s.clientError(w, r, http.StatusBadRequest, errors.New("could not read the photo"))
		return
	}
	if len(names) > 400 {
		names = names[:400]
	}
	system := `You look at a photo of a retail shop shelf in India. Report products from the distributor's catalogue that you can see on the shelf, and how full their space looks.
Output JSON {"items":[{"name":"<product as written on the pack>","level":"empty|low|ok"}]}. Only list products you can actually see or whose clearly empty labelled spot you see. Do not guess.
Catalogue: ` + strings.Join(names, "; ")
	raw, err := vp.CompleteJSONWithImage(r.Context(), system, "Which catalogue products are low or empty on this shelf?", img)
	if err != nil {
		s.clientError(w, r, http.StatusBadGateway, errors.New("the photo could not be read right now"))
		return
	}
	var parsed struct {
		Items []struct {
			Name  string `json:"name"`
			Level string `json:"level"`
		} `json:"items"`
	}
	_ = json.Unmarshal([]byte(strings.TrimSpace(raw)), &parsed)
	type seen struct {
		ItemID   string `json:"item_id,omitempty"`
		ItemName string `json:"item_name,omitempty"`
		Seen     string `json:"seen_as"`
		Level    string `json:"level"`
		Matched  bool   `json:"matched"`
	}
	out := []seen{}
	byID := map[string]string{}
	for _, d := range docs {
		byID[d.ID] = d.Names[0]
	}
	for _, it := range parsed.Items {
		x := seen{Seen: it.Name, Level: strings.ToLower(it.Level)}
		if ids := search.Rank(it.Name, docs, 2); len(ids) == 1 || (len(ids) > 1 && search.Score(it.Name, byID[ids[0]]) >= search.Score(it.Name, byID[ids[1]])+0.3) {
			x.ItemID, x.ItemName, x.Matched = ids[0], byID[ids[0]], true
		}
		out = append(out, x)
	}
	var bal int
	err = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		bal, err = ai.ChargeModelUse(r.Context(), tx, claims.CompanyID, claims.UserID, "AI_SHELF_PHOTO", vp.Name(), 2)
		return err
	})
	if errors.Is(err, ai.ErrInsufficientCredits) {
		s.clientError(w, r, http.StatusPaymentRequired, err)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "model_used": vp.Name(), "ai_credits_after": bal})
}
