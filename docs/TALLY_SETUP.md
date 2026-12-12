# Connecting a customer's Tally

The connector (`agent-lan.exe`) runs on the customer's computer. It calls
OrderBeat; nothing calls in, so no router or static IP setup is needed.

Choose one way per customer:

| The customer allows | Use |
|---|---|
| A program on the Tally computer | **A. Connector** (best) |
| A file added inside Tally, but no port | **B. Add-on** (see [tdl/README.md](../tdl/README.md)). |
| Neither | **C. Files**, by hand |

## A. Connector

1. **Put it on the same computer as Tally.** Then Tally's port never has to be
   open to other computers.
2. In Tally: F1 (Help) > Settings > Connectivity > Client/Server: TallyPrime
   acts as **Both** (or Server), port **9000**. Restart Tally.
3. Tally itself does not ask for a password on this port: anyone who can reach
   it can read the books. Close it to other computers, in an administrator
   PowerShell:
   ```powershell
   New-NetFirewallRule -DisplayName "Tally port 9000: this computer only" -Direction Inbound -Protocol TCP -LocalPort 9000 -Action Block
   ```
   Programs on the same computer still reach it. If other computers use Tally
   through this one (a Tally server), check that they still work; if not,
   allow only their addresses instead.
4. In OrderBeat: Settings > Tally, make a connector key. Set these for the
   connector (system environment variables):

   | Name | Value |
   |---|---|
   | `CLOUD_API_URL` | `https://api.orderbeat.in` |
   | `COMPANY_ID` | from OrderBeat |
   | `AGENT_LAN_TOKEN` | the connector key. Keep it secret. |
   | `TALLY_COMPANY_NAME` | exactly as in Tally |
   | `TALLY_COMPANY_GUID` | the company's GUID in Tally |
5. Run `agent-lan.exe` with Tally open on that company. To start it with the
   computer, add it to Windows Task Scheduler.
6. The first read takes a while: every customer, item and voucher is read once.
   Balances and stock follow within five minutes.

Set `FIGURES_INTERVAL` (such as `15m`) if reading balances and stock slows Tally.

If the connector is on another computer, set `TALLY_HTTP_URL` to
`http://<tally computer>:9000` and allow only that one address in the firewall.

## B. Add-on

For Tally on a cloud or remote-desktop server, where the connector cannot run
next to it. The add-on is a file loaded inside Tally; it calls OrderBeat, so
here too no IP address, port or router setting is needed on the Tally side.

**Not yet tried in a real Tally.** See the add-on checks in
[MANUAL_TEST_BACKLOG.md](MANUAL_TEST_BACKLOG.md) before offering it.

1. Copy the add-on to the Tally computer. For testing, the source file
   `tdl/orderbeat_sync.tdl` works as it is; customers get the built `.tcp`
   ([tdl/README.md](../tdl/README.md) says how to build it).
2. In Tally: F1 (Help) > TDLs & Add-ons > F4 (Manage Local TDLs). Set **Load
   selected TDL files on startup** to Yes and give the file's full path, such
   as `C:\OrderBeat\orderbeat_sync.tdl`. Tally shows whether it loaded; errors
   are also written to `tdlerror.log` in Tally's folder.
3. Open the company. Gateway of Tally > OrderBeat > OrderBeat Settings (Alt+S):

   | Field | Value |
   |---|---|
   | OrderBeat URL | blank, which means `https://api.orderbeat.in`. Only for testing against another OrderBeat, such as `http://192.168.1.20:8080` |
   | Workspace code | the one used to sign in to OrderBeat |
   | Agent token | the connector key from OrderBeat. Keep it secret. |

   These are kept per company, so each company in Tally is set up on its own.
   A company left blank is not synced.
4. Press Sync Now (Alt+O). After that it runs by itself every few minutes;
   how often, and what it sends, is set in OrderBeat.

## Other tools connected to Tally

Another program or add-on that syncs with Tally can usually run next to
OrderBeat: both are clients of Tally, which serves them one request at a time.
Not yet tried with a particular other tool, so ask what else connects to the
customer's Tally when onboarding, and which voucher types it writes to.

- **Port 9000** is Tally's, and any number of programs can call it. Nothing to change.
- **Vouchers.** OrderBeat knows its own by its own ID and number, so it never
  mistakes another tool's for its own. Orders or invoices another tool puts in
  Tally are read into OrderBeat like any made in Tally.
- **Give OrderBeat its own voucher types** (the ones on its Invoices page). Two
  tools numbering by hand in one type can take each other's numbers, and Tally
  refuses the duplicate.
- **Rules another add-on adds**, such as a field that must be filled before a
  voucher is saved, make Tally refuse OrderBeat's vouchers. Sync then stops with
  Tally's reason under Tally sync (see below); OrderBeat must be changed to
  fill that field in.
- **The same customer or voucher changed by both tools:** the last change wins
  in Tally. Where OrderBeat sees a clash it lists it under Tally sync to resolve,
  rather than overwrite.
- **Speed.** Two tools reading a lot at once, especially during OrderBeat's
  first full read, can slow Tally for a few minutes. If it keeps happening, set
  `FIGURES_INTERVAL` (such as `15m`) for the connector.

If the other tool writes vouchers, send one test order through OrderBeat
before going live and check it in Tally.

## When something goes wrong

Both show in OrderBeat under **Tally sync**.

**Sync stopped: Tally refused a voucher.** Usually a customer, item or ledger
the voucher names is not in Tally. OrderBeat stops sending rather than skip it,
so later vouchers do not reach Tally ahead of it.
1. Read Tally's reason in the red banner and the failed list, such as
   "Ledger 'Sharma Stores' does not exist!".
2. Fix the cause: create the missing customer, item or ledger in Tally, or
   correct its name in Tally or in OrderBeat. A rename in Tally reaches
   OrderBeat within a few minutes; retry after it has.
3. Press **Mark Fixed / Retry** on each failed item, then **Verify Fixed &
   Resume Sync**. The held vouchers go to Tally in their order. If the cause
   is not fixed, the voucher fails again and sync stops again; nothing is lost.

**An invoice or credit note has a different number in Tally.** Its voucher type
in Tally numbers vouchers itself and replaced OrderBeat's number. The number
OrderBeat gave is the one on the customer's copy and in GST returns.
1. In Tally, alter the voucher type (the ones set on OrderBeat's Invoices page)
   and set its numbering to Manual, preventing duplicates.
2. Correct each voucher listed in the amber warning to OrderBeat's number.

Orders that Tally numbers itself are fine: OrderBeat keeps its own number in
the order's reference.

## C. Files

Uses the same program and settings, without a port.

**Orders to Tally**
```
agent-lan.exe export orders-11dec.xml
```
In Tally: Import > Transactions (or Masters), and choose the file. **Import it
before making another, and keep a copy:** OrderBeat counts what is in it as sent.

**Tally to OrderBeat**: in Tally, Export > Masters (and then Transactions) as
XML, then
```
agent-lan.exe import masters.xml
agent-lan.exe import transactions.xml
```
Balances and stock are not in these files, so OrderBeat does not show them.
