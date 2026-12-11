package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/db"
)

// Passkey sign-in uses WebAuthn discoverable credentials: the browser or phone
// keeps the private key; the server stores only the public key and verifies a
// signed challenge. Each ceremony has a begin step (returns options plus a
// session id) and a finish step (verifies the authenticator's response).

const passkeySessionTTL = 5 * time.Minute

var ErrPasskeySession = errors.New("passkey request expired; please try again")

// ErrPasskeyNotFound: the passkey is not the signed-in person's (404, not a sign-out).
var ErrPasskeyNotFound = errors.New("passkey not found")

type passkeyUser struct {
	id, name, display string
	creds             []webauthn.Credential
}

func (u *passkeyUser) WebAuthnID() []byte                         { return []byte(u.id) }
func (u *passkeyUser) WebAuthnName() string                       { return u.name }
func (u *passkeyUser) WebAuthnDisplayName() string                { return u.display }
func (u *passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

// PasskeyInfo is what the API lists for a user's registered passkeys.
type PasskeyInfo struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	CreatedAt  string `json:"created_at"`
	LastUsedAt string `json:"last_used_at"`
}

func (s *Service) webAuthn() (*webauthn.WebAuthn, error) {
	return webauthn.New(&webauthn.Config{
		RPDisplayName: "OrderBeat",
		RPID:          s.Cfg.WebAuthnRPID,
		RPOrigins:     s.Cfg.WebAuthnOrigins,
	})
}

func loadPasskeyUser(ctx context.Context, tx pgx.Tx, companyID, userID string) (*passkeyUser, string, error) {
	u := &passkeyUser{id: userID}
	var status, phone string
	if err := tx.QueryRow(ctx, `
		SELECT full_name, phone_e164, status FROM users WHERE id::text = $1 AND company_id = $2
	`, userID, companyID).Scan(&u.display, &phone, &status); err != nil {
		return nil, "", fmt.Errorf("%w: user not found", ErrUnauthorized)
	}
	u.name = phone
	rows, err := tx.Query(ctx, `SELECT credential_json FROM user_passkeys WHERE user_id::text = $1 AND credential_json IS NOT NULL`, userID)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, "", err
		}
		var c webauthn.Credential
		if json.Unmarshal(raw, &c) == nil {
			u.creds = append(u.creds, c)
		}
	}
	return u, status, rows.Err()
}

func saveCeremony(ctx context.Context, tx pgx.Tx, companyID, userID, purpose string, sd *webauthn.SessionData) (string, error) {
	raw, err := json.Marshal(sd)
	if err != nil {
		return "", err
	}
	id := uuid.NewString()
	var uid any
	if userID != "" {
		uid = userID
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO webauthn_sessions (id, company_id, user_id, purpose, session_data, expires_at)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6)
	`, id, companyID, uid, purpose, string(raw), time.Now().UTC().Add(passkeySessionTTL))
	return id, err
}

// takeCeremony loads and deletes a ceremony session so it can be used only once.
func takeCeremony(ctx context.Context, tx pgx.Tx, sessionID, purpose string) (webauthn.SessionData, string, error) {
	var sd webauthn.SessionData
	var raw []byte
	var userID string
	err := tx.QueryRow(ctx, `
		DELETE FROM webauthn_sessions
		WHERE id::text = $1 AND purpose = $2 AND expires_at > NOW()
		RETURNING session_data, COALESCE(user_id::text, '')
	`, sessionID, purpose).Scan(&raw, &userID)
	if err != nil {
		return sd, "", ErrPasskeySession
	}
	if err := json.Unmarshal(raw, &sd); err != nil {
		return sd, "", ErrPasskeySession
	}
	return sd, userID, nil
}

// BeginPasskeyRegistration starts adding a passkey to the signed-in user.
func (s *Service) BeginPasskeyRegistration(ctx context.Context, claims *Claims) (*protocol.CredentialCreation, string, error) {
	wa, err := s.webAuthn()
	if err != nil {
		return nil, "", err
	}
	var opts *protocol.CredentialCreation
	var sessionID string
	err = s.Store.WithTenantTx(ctx, claims.CompanyID, func(tx pgx.Tx) error {
		user, _, err := loadPasskeyUser(ctx, tx, claims.CompanyID, claims.UserID)
		if err != nil {
			return err
		}
		exclude := make([]protocol.CredentialDescriptor, 0, len(user.creds))
		for _, c := range user.creds {
			exclude = append(exclude, c.Descriptor())
		}
		creation, sd, err := wa.BeginRegistration(user,
			webauthn.WithExclusions(exclude),
			webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		)
		if err != nil {
			return err
		}
		opts = creation
		sessionID, err = saveCeremony(ctx, tx, claims.CompanyID, claims.UserID, "REGISTER", sd)
		return err
	})
	return opts, sessionID, err
}

// FinishPasskeyRegistration verifies the authenticator's attestation and stores the public key.
func (s *Service) FinishPasskeyRegistration(ctx context.Context, claims *Claims, sessionID, label string, body io.Reader) (string, error) {
	wa, err := s.webAuthn()
	if err != nil {
		return "", err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBody(body)
	if err != nil {
		// The person is signed in; a bad response is a bad request, not a sign-out.
		return "", errors.New("invalid passkey response")
	}
	label = strings.TrimSpace(label)
	if label == "" {
		label = "Passkey"
	}
	id := uuid.NewString()
	err = s.Store.WithTenantTx(ctx, claims.CompanyID, func(tx pgx.Tx) error {
		sd, sessUser, err := takeCeremony(ctx, tx, sessionID, "REGISTER")
		if err != nil {
			return err
		}
		if sessUser != claims.UserID {
			return ErrPasskeySession
		}
		user, _, err := loadPasskeyUser(ctx, tx, claims.CompanyID, claims.UserID)
		if err != nil {
			return err
		}
		cred, err := wa.CreateCredential(user, sd, parsed)
		if err != nil {
			return fmt.Errorf("%w: passkey could not be verified", ErrUnauthorized)
		}
		credJSON, _ := json.Marshal(cred)
		if _, err := tx.Exec(ctx, `
			INSERT INTO user_passkeys (id, company_id, user_id, credential_id, public_key_cbor, sign_count, label, credential_json)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb)
		`, id, claims.CompanyID, claims.UserID, base64.RawURLEncoding.EncodeToString(cred.ID), cred.PublicKey,
			int64(cred.Authenticator.SignCount), label, string(credJSON)); err != nil {
			return err
		}
		return db.LogAudit(ctx, tx, claims.CompanyID, claims.UserID, "PASSKEY_REGISTERED", "USER_PASSKEY", id, map[string]string{"label": label})
	})
	return id, err
}

// ListPasskeys returns the signed-in user's passkeys.
func (s *Service) ListPasskeys(ctx context.Context, claims *Claims) ([]PasskeyInfo, error) {
	out := make([]PasskeyInfo, 0)
	err := s.Store.WithTenantTx(ctx, claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id::text, label, created_at::text, COALESCE(last_used_at::text, '')
			FROM user_passkeys WHERE user_id::text = $1 AND credential_json IS NOT NULL
			ORDER BY created_at DESC
		`, claims.UserID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p PasskeyInfo
			if err := rows.Scan(&p.ID, &p.Label, &p.CreatedAt, &p.LastUsedAt); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}

// DeletePasskey removes one of the signed-in user's passkeys.
func (s *Service) DeletePasskey(ctx context.Context, claims *Claims, passkeyID string) error {
	return s.Store.WithTenantTx(ctx, claims.CompanyID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM user_passkeys WHERE id::text = $1 AND user_id::text = $2`, passkeyID, claims.UserID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrPasskeyNotFound
		}
		return db.LogAudit(ctx, tx, claims.CompanyID, claims.UserID, "PASSKEY_REMOVED", "USER_PASSKEY", passkeyID, nil)
	})
}

func (s *Service) companyForWorkspace(ctx context.Context, workspaceCode string) (string, error) {
	var companyID string
	if err := s.Store.Pool.QueryRow(ctx, `SELECT id::text FROM companies WHERE UPPER(workspace_code) = UPPER($1)`,
		strings.TrimSpace(workspaceCode)).Scan(&companyID); err != nil {
		return "", fmt.Errorf("%w: unknown workspace_code", ErrUnauthorized)
	}
	return companyID, nil
}

// BeginPasskeyLogin starts a passwordless sign-in for a workspace.
func (s *Service) BeginPasskeyLogin(ctx context.Context, workspaceCode string) (*protocol.CredentialAssertion, string, error) {
	wa, err := s.webAuthn()
	if err != nil {
		return nil, "", err
	}
	companyID, err := s.companyForWorkspace(ctx, workspaceCode)
	if err != nil {
		return nil, "", err
	}
	assertion, sd, err := wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, "", err
	}
	var sessionID string
	err = s.Store.WithTenantTx(ctx, companyID, func(tx pgx.Tx) error {
		var err error
		sessionID, err = saveCeremony(ctx, tx, companyID, "", "LOGIN", sd)
		return err
	})
	return assertion, sessionID, err
}

// FinishPasskeyLogin verifies the signed challenge and opens a session.
func (s *Service) FinishPasskeyLogin(ctx context.Context, workspaceCode, sessionID, fingerprint, label string, body io.Reader) (*LoginResponse, error) {
	wa, err := s.webAuthn()
	if err != nil {
		return nil, err
	}
	companyID, err := s.companyForWorkspace(ctx, workspaceCode)
	if err != nil {
		return nil, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBody(body)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid passkey response", ErrUnauthorized)
	}
	if strings.TrimSpace(fingerprint) == "" {
		fingerprint = "passkey-web"
	}
	if strings.TrimSpace(label) == "" {
		label = "Passkey sign-in"
	}
	var out LoginResponse
	err = s.Store.WithTenantTx(ctx, companyID, func(tx pgx.Tx) error {
		sd, _, err := takeCeremony(ctx, tx, sessionID, "LOGIN")
		if err != nil {
			return err
		}
		var status string
		handler := func(rawID, userHandle []byte) (webauthn.User, error) {
			u, st, err := loadPasskeyUser(ctx, tx, companyID, string(userHandle))
			status = st
			return u, err
		}
		user, cred, err := wa.ValidatePasskeyLogin(handler, sd, parsed)
		if err != nil {
			return fmt.Errorf("%w: passkey not recognised", ErrUnauthorized)
		}
		if cred.Authenticator.CloneWarning {
			return fmt.Errorf("%w: this passkey may have been copied; sign in with OTP and re-register it", ErrForbidden)
		}
		if status != "ACTIVE" {
			return fmt.Errorf("%w: user status is %s", ErrForbidden, status)
		}
		credJSON, _ := json.Marshal(cred)
		if _, err := tx.Exec(ctx, `
			UPDATE user_passkeys SET sign_count = $2, credential_json = $3::jsonb, last_used_at = NOW()
			WHERE credential_id = $1
		`, base64.RawURLEncoding.EncodeToString(cred.ID), int64(cred.Authenticator.SignCount), string(credJSON)); err != nil {
			return err
		}
		userID := string(user.WebAuthnID())
		if err := tx.QueryRow(ctx, `SELECT id::text, full_name, role, can_manage_sync FROM users WHERE id::text = $1`, userID).
			Scan(&out.UserID, &out.FullName, &out.Role, &out.CanManageSync); err != nil {
			return fmt.Errorf("%w: user not found", ErrUnauthorized)
		}
		return s.issueSession(ctx, tx, companyID, &out, fingerprint, label, "PASSKEY")
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}
