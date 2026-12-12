# OrderBeat TallyPrime add-on (`.tdl` → `.tcp`)

The add-on runs inside TallyPrime and syncs with OrderBeat over HTTPS. Use it where
Tally is hosted (cloud / remote desktop) and the LAN agent cannot be installed.
Tally only makes outgoing calls, so no port has to be opened on the Tally server.

## What it does

Every minute (while a company is open in Tally):

- **Checks OrderBeat** for a newer add-on version and for changed settings, and
  applies the settings at once (how often to sync, what to send, voucher types,
  ledger and stock groups to include).
- **Version gate.** If OrderBeat has marked a newer `.tcp` as *required* for the company, the add-on
  stops syncing and shows *SYNC PAUSED* on its screen until an admin installs the new
  build. OrderBeat enforces this on its side too: an outdated add-on is not given a
  sync run.

Every *N* minutes (set in OrderBeat; default 5), or on **Sync Now**:

1. **OrderBeat → Tally**
   - Units: simple units, then compound units (e.g. *Box of 12 Pcs*, then
     *Case of 12 Box of 12 Pcs*) for items with three or more units.
   - Stock groups.
   - Customers and items: created, or altered by their current Tally name (renames
     and address changes included). Items get units, HSN/GST rate and the standard selling price. Units
     are not changed on an existing item, because Tally refuses that once it has entries.
   - Invoices and credit notes made in OrderBeat.
   - Orders and receipts with item lines (unit-aware quantities and rates), party,
     sales and GST ledgers, and the bill reference on receipts.
   - Before writing a voucher, the add-on checks that the voucher type, customer,
     items and ledgers exist, and reports exactly which one is missing.
   - A voucher already in Tally with the same OrderBeat reference is not created twice.
2. **Tally → OrderBeat**: customers, items and sales orders changed in Tally since the
   last sync, oldest first, up to 500 of each per run (the rest follow on the next run).
3. **Results**: every record's result (synced, or failed with the reason) goes back to
   OrderBeat as it happens, through the same paths the LAN agent uses. So a failed
   order lands in the dead-letter queue and pauses orders, just as with the agent.
   A run summary is sent at the end. Back office sees runs and per-record results in
   **Sync Center → Tally add-on**.

## Setting up a company

1. In OrderBeat, create an agent token (**Admin → Companies & FY → Generate Agent Key**).
   **Sync Center → Tally add-on** shows the OrderBeat URL to use.
2. In Tally: **Gateway of Tally → OrderBeat → OrderBeat Settings** (Alt+S): enter the URL,
   the workspace code (the one used to sign in to OrderBeat) and the token.
3. Press **Sync Now** (Alt+O). After that it runs by itself.

## Building and releasing

1. In `orderbeat_sync.tdl`, set `OBTDLVersion` to the new version (e.g. `13.28.1`).
   **It must match the version you enter in Super-Admin**, or OrderBeat will keep
   asking for an update.
2. Open **TallyPrime Developer**, load `tdl/orderbeat_sync.tdl`, then **Project → Build → Build TCP**.
3. Super-Admin (`/admin?tab=tcp`): upload the `.tcp`, enter the same version, then
   promote BETA → STABLE with a rollout %. A new build is optional: older add-ons keep
   syncing. Tick **Required** only when they must not; companies in the rollout then see
   *SYNC PAUSED* until their admin installs the new file (Gateway of Tally → F1 Help →
   TDLs & Add-ons).

The LAN agent can also download verified builds (`agent-lan` polls
`/v1/agent/tdl/latest` and checks the SHA-256 and Ed25519 signature).

## Fields that can be switched on and off

One `.tcp` serves every company. The add-on always sends a fixed list of extra details
(contact, email, PIN, PAN, credit period, stock category), and OrderBeat keeps the ones
the company switched on under **Tally fields**. So switching one needs no new `.tcp`.

A company's own custom fields (UDFs) are read through a small second file. In OrderBeat,
under **Tally fields**, add each field by its TDL name, set it to From Tally, and press
**Download fields file**. Load `orderbeat_fields.tdl` in Tally next to the add-on, and
download it again when those fields change. It only reads. A wrong name makes Tally show
an error when it loads the file. MRP and part numbers need the LAN connector.

The same file reads order fields set to Read it from Tally on the Order fields page: it
gives the add-on's list of Tally orders a value to send (`OBExtras`, empty in the add-on
itself). Writing any of these into Tally still needs the LAN connector.

`tests/custom_field_test.tdl` is an experiment that could one day do without the second file.

## Invoices

From 13.31.0 the add-on writes invoices and credit notes made in OrderBeat. OrderBeat
holds them back from older add-ons, which would book them wrongly.

## Server endpoints (agent token + `X-Workspace-Code` (or `X-Company-ID`) + `X-OrderBeat-TDL-Version`)

| Call | Purpose |
|---|---|
| `GET /v1/tdl/sync/start` | version gate, settings, new run with its plan (`check_only=1`: gate and settings only) |
| `GET /v1/tdl/sync/runs/{run}/units`, `groups`, `masters`, `vouchers` | flat lists to write |
| `GET /v1/tdl/sync/runs/{run}/vouchers/{txn}/lines`, `ledgers` | one voucher's lines and ledger entries |
| `POST /v1/tdl/sync/runs/{run}/result` | one record's result |
| `POST /v1/tdl/sync/runs/{run}/inbound` | one record changed in Tally |
| `POST /v1/tdl/sync/runs/{run}/finish` | run summary |

## Not yet proven on a real Tally

None of this TDL has been compiled or run yet. Everything in
`docs/MANUAL_TEST_BACKLOG.md` under *Tally add-on* has to be checked in a test
company before release, especially HTTP JSON collections, object creation from
functions, GST details on items, rate/quantity text on voucher lines, and the timer.
