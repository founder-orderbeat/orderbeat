# OrderBeat TallyPrime TDL (`.tdl` -> `.tcp`)

## 1. What `tdl/orderbeat_sync.tdl` Includes
- **OrderBeat UDFs**: `OrderBeatSyncTxnID`, `OrderBeatOrigin`, `OrderBeatAlterID`, `OrderBeatWSCode`, `OrderBeatCloudURL`, `OrderBeatAgentToken`.
- **Gateway of Tally → OrderBeat Sync Status**: Displays active Tally company name, `$CompanyGUID`, books start date, current `$$AlterID`, XML HTTP status, and `TDL_HTTPS` settings.
- **Voucher Screen Sync Badge**: Displays read-only `OrderBeat Ref` (`OrderBeatSyncTxnID`) above the narration on synced vouchers.
- **`OrderBeatCompanyInfo` XML Export**: Exports `<COMPANY><NAME>`, `<GUID>`, and `<ALTERID>` for `AGENT_LAN` company-mismatch checks.
- **Delta Collections**: `OrderBeatDeltaLedgers`, `OrderBeatDeltaItems`, and `OrderBeatDeltaVouchers` filtered by `##OrderBeatMinAlterID`.
- **`TDL_HTTPS` Heartbeat**: `Send Heartbeat (TDL_HTTPS)` (`Alt+O`) button/function (`OrderBeatSendHeartbeat`) for direct Tally → Cloud heartbeat checks.

## 2. Compiling `.tdl` to `.tcp`
1. Open **TallyPrime Developer**.
2. Load `tdl/orderbeat_sync.tdl`.
3. Choose **Project -> Build -> Build TCP** (target TallyPrime Release 2.1+ / 4.x) to produce `orderbeat-<version>.tcp`.

## 3. Signing & OTA Rollout
1. Sign in as Platform Super-Admin (`/admin?tab=tcp`).
2. Upload the compiled `.tcp` file and enter the semantic version (e.g. `13.18.2`).
3. The backend computes `SHA-256` and signs `orderbeat-tcp:v1:<version>:<sha256>` with the platform **Ed25519** private key.
4. Promote the build from `BETA` to `STABLE` and set the Canary Rollout % (`0–100%`).

## 4. `AGENT_LAN` Verification & Auto-Download
`agent-lan` polls `GET /v1/agent/tdl/latest`, downloads `/v1/agent/tdl/builds/{id}/artifact`, verifies both the SHA-256 digest and the Ed25519 signature, and writes the verified `.tcp` file to `TDL_INSTALL_DIR` (default `./tdl-ota/`).

Optional environment variables in `agent-lan`:
- `TDL_INSTALL_DIR` — directory where verified `.tcp` builds and `current.json` are written (default `./tdl-ota`).
- `TDL_PUBLIC_KEY_B64` — pinned base64 Ed25519 public key (falls back to `public_key_b64` from `/v1/agent/tdl/latest` in dev).
