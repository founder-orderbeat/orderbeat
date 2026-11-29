package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/quicksilver/backend-api/backend/internal/licensing"
)

func main() {
	keygen := flag.Bool("keygen", false, "Generate a new Ed25519 signing keypair")
	privB64 := flag.String("priv", "", "Base64-encoded Ed25519 private key")
	companyID := flag.String("company", "00000000-0000-0000-0000-000000000001", "Company UUID")
	customer := flag.String("customer", "Acme Distribution Pvt Ltd", "Customer legal name")
	mode := flag.String("mode", licensing.ModeOnPremConnected, "SAAS | ONPREM_CONNECTED | ONPREM_AIRGAPPED")
	plan := flag.String("plan", "ENTERPRISE", "Plan tier")
	seats := flag.Int("seats", 25, "Max active user seats")
	days := flag.Int("days", 365, "License validity days")
	grace := flag.Int("grace", 14, "Grace period days")
	flag.Parse()

	if *keygen {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("LICENSE_PUBLIC_KEY_B64=%s\n", base64.StdEncoding.EncodeToString(pub))
		fmt.Printf("LICENSE_PRIVATE_KEY_B64=%s\n", base64.StdEncoding.EncodeToString(priv))
		return
	}

	if *privB64 == "" {
		log.Fatal("pass -keygen or -priv <base64-private-key>")
	}
	privBytes, err := base64.StdEncoding.DecodeString(*privB64)
	if err != nil || len(privBytes) != ed25519.PrivateKeySize {
		log.Fatal("invalid base64 ed25519 private key")
	}

	now := time.Now().UTC()
	tok, err := licensing.SignPayload(ed25519.PrivateKey(privBytes), licensing.Payload{
		LicenseID:       "LIC-" + uuid.NewString()[:8],
		CompanyID:       *companyID,
		CustomerName:    *customer,
		DeploymentMode:  *mode,
		PlanTier:        *plan,
		MaxCompanies:    3,
		MaxActiveUsers:  *seats,
		Entitlements:    map[string]bool{"ai_enabled": true, "fy_split_enabled": true, "sync_delegation": true},
		AIKeyMode:       "MANAGED_GATEWAY",
		IssuedAt:        now,
		ExpiresAt:       now.Add(time.Duration(*days) * 24 * time.Hour),
		GracePeriodDays: *grace,
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(tok)
}
