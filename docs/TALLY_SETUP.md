# Connecting a customer's Tally

The connector (`agent-lan.exe`) runs on the customer's computer. It calls
OrderBeat; nothing calls in, so no router or static IP setup is needed.

Choose one way per customer:

| The customer allows | Use |
|---|---|
| A program on the Tally computer | **A. Connector** (best) |
| A file added inside Tally, but no port | **B. Add-on** (see [tdl/README.md](../tdl/README.md)). Invoices are made in Tally. |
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
