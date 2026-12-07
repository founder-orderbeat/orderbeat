package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type tdlBuildInfo struct {
	ID             string `json:"id"`
	Version        string `json:"version"`
	SHA256Hex      string `json:"sha256_hex"`
	SizeBytes      int64  `json:"size_bytes"`
	SignatureB64   string `json:"signature_b64"`
	ReleaseNotes   string `json:"release_notes"`
	Channel        string `json:"channel"`
	RolloutPercent int    `json:"rollout_percent"`
}

type tdlLatestResponse struct {
	OTAChannel   string        `json:"ota_channel"`
	Build        *tdlBuildInfo `json:"build"`
	DownloadURL  string        `json:"download_url"`
	PublicKeyB64 string        `json:"public_key_b64"`
}

type tdlManifest struct {
	Version      string `json:"version"`
	SHA256Hex    string `json:"sha256_hex"`
	SignatureB64 string `json:"signature_b64"`
	Channel      string `json:"channel"`
	FilePath     string `json:"file_path"`
	UpdatedAt    string `json:"updated_at"`
}

func tcpSigningMessage(version, sha256Hex string) []byte {
	return []byte("orderbeat-tcp:v1:" + version + ":" + sha256Hex)
}

func verifyAndSaveTDLArtifact(dir string, build tdlBuildInfo, artifact []byte, pubKeyB64 string) (string, error) {
	if strings.TrimSpace(build.Version) == "" || strings.TrimSpace(build.SHA256Hex) == "" || strings.TrimSpace(build.SignatureB64) == "" {
		return "", errors.New("incomplete build metadata")
	}
	sum := sha256.Sum256(artifact)
	actualSHA := hex.EncodeToString(sum[:])
	if !strings.EqualFold(actualSHA, build.SHA256Hex) {
		return "", fmt.Errorf("sha256 mismatch: got %s want %s", actualSHA, build.SHA256Hex)
	}
	pubRaw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pubKeyB64))
	if err != nil || len(pubRaw) != ed25519.PublicKeySize {
		return "", errors.New("invalid ed25519 public key")
	}
	sigRaw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(build.SignatureB64))
	if err != nil || len(sigRaw) != ed25519.SignatureSize {
		return "", errors.New("invalid ed25519 signature encoding")
	}
	msg := tcpSigningMessage(build.Version, build.SHA256Hex)
	if !ed25519.Verify(ed25519.PublicKey(pubRaw), msg, sigRaw) {
		return "", errors.New("ed25519 signature verification failed")
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create tdl dir: %w", err)
	}
	safeVer := strings.ReplaceAll(build.Version, "/", "_")
	targetPath := filepath.Join(dir, fmt.Sprintf("orderbeat-%s.tcp", safeVer))
	tmpPath := targetPath + ".tmp"
	if err := os.WriteFile(tmpPath, artifact, 0o644); err != nil {
		return "", fmt.Errorf("write tmp tcp: %w", err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("install tcp: %w", err)
	}

	// Maintain a stable path (orderbeat-current.tcp) so TallyPrime Manage Local TDLs never needs path edits on OTA upgrades.
	currentPath := filepath.Join(dir, "orderbeat-current.tcp")
	currentTmp := currentPath + ".tmp"
	if err := os.WriteFile(currentTmp, artifact, 0o644); err == nil {
		if err := os.Rename(currentTmp, currentPath); err != nil {
			_ = os.Remove(currentTmp)
		}
	}

	manifest := tdlManifest{
		Version:      build.Version,
		SHA256Hex:    actualSHA,
		SignatureB64: build.SignatureB64,
		Channel:      build.Channel,
		FilePath:     targetPath,
		UpdatedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if rawManifest, err := json.MarshalIndent(manifest, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "current.json"), rawManifest, 0o644)
	}
	return targetPath, nil
}

func checkAndApplyTDLUpdate(cfg Config) error {
	if cfg.TDLDir == "" {
		return nil
	}
	u := cfg.CloudBaseURL + "/v1/agent/tdl/latest?company_id=" + url.QueryEscape(cfg.CompanyID)
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.AgentToken)
	req.Header.Set("X-Company-ID", cfg.CompanyID)
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("tdl latest returned HTTP %d", resp.StatusCode)
	}
	var latest tdlLatestResponse
	if err := json.NewDecoder(resp.Body).Decode(&latest); err != nil {
		return err
	}
	if latest.Build == nil || latest.DownloadURL == "" {
		return nil
	}

	// Skip download if current manifest already matches version and sha256
	if rawMan, err := os.ReadFile(filepath.Join(cfg.TDLDir, "current.json")); err == nil {
		var cur tdlManifest
		if json.Unmarshal(rawMan, &cur) == nil &&
			cur.Version == latest.Build.Version &&
			strings.EqualFold(cur.SHA256Hex, latest.Build.SHA256Hex) {
			if _, statErr := os.Stat(cur.FilePath); statErr == nil {
				return nil
			}
		}
	}

	// The verification key must come from the agent itself (built in, or set by the
	// operator on this PC). A key sent by the server is never trusted: anyone able
	// to tamper with that response could otherwise sign their own TDL.
	pubKeyB64 := trustedTDLPublicKey(cfg)
	if pubKeyB64 == "" {
		return errors.New("no trusted TDL public key: build the agent with -ldflags \"-X main.embeddedTDLPublicKeyB64=...\" or set TDL_PUBLIC_KEY_B64")
	}

	dlURL := cfg.CloudBaseURL + latest.DownloadURL + "?company_id=" + url.QueryEscape(cfg.CompanyID)
	dlReq, err := http.NewRequest(http.MethodGet, dlURL, nil)
	if err != nil {
		return err
	}
	dlReq.Header.Set("Authorization", "Bearer "+cfg.AgentToken)
	dlReq.Header.Set("X-Company-ID", cfg.CompanyID)
	dlResp, err := cfg.HTTPClient.Do(dlReq)
	if err != nil {
		return err
	}
	defer dlResp.Body.Close()
	if dlResp.StatusCode >= 400 {
		return fmt.Errorf("tdl artifact download returned HTTP %d", dlResp.StatusCode)
	}
	artifact, err := io.ReadAll(io.LimitReader(dlResp.Body, 25<<20))
	if err != nil {
		return err
	}

	installedPath, err := verifyAndSaveTDLArtifact(cfg.TDLDir, *latest.Build, artifact, pubKeyB64)
	if err != nil {
		return err
	}
	log.Printf("[AGENT_LAN] Installed verified .tcp v%s (%s) -> %s", latest.Build.Version, latest.OTAChannel, installedPath)
	return nil
}

// embeddedTDLPublicKeyB64 is set at build time:
//   go build -ldflags "-X main.embeddedTDLPublicKeyB64=<base64 ed25519 public key>"
var embeddedTDLPublicKeyB64 = ""

// trustedTDLPublicKey returns the operator-configured key, else the built-in one.
func trustedTDLPublicKey(cfg Config) string {
	if k := strings.TrimSpace(cfg.TDLPublicKeyB64); k != "" {
		return k
	}
	return strings.TrimSpace(embeddedTDLPublicKeyB64)
}
