# Manual test backlog

Manual testing is on hold. Every check that needs a person, a real Tally company,
a phone or the full test run goes here, so nothing is lost. Tick items off as they
are done; add new ones at the bottom of the right section.

Last updated: 2026-12-11 (branch `main`).

## Automated run (on a Mac with Postgres)

- [x] Go build, vet and tests; web and phone typecheck; phone tests. These now run on
      GitHub on every push (see "Automated since Dec 2026").

## Needs a real Tally company

Use a test company that has: a compound unit item (e.g. Case of 12 Box of 12 Pcs),
an item with an alternate unit, a weight-based item, and at least two customers.

### Units (roadmap 1)
- [ ] Unit masters (simple and compound) and item BASEUNITS / ADDITIONALUNITS /
      DENOMINATOR / CONVERSION are read correctly; each item's ladder in OrderBeat
      matches Tally.
- [ ] A sales order for a compound-unit item is accepted with a quantity like
      "2.25 Case" (decimal in the first unit). If Tally wants "2 Case 3 Box", change
      `units.Ladder.TallyQty`.
- [ ] Order with loose pieces on a legacy item (no Tally units) goes in as
      "1.5 Box" and the amount matches.
- [ ] Free quantity (scheme) shows as ACTUALQTY > BILLEDQTY in Tally.
- [ ] Rate in a smaller unit (e.g. 118.3333/Pcs) does not change the line amount.

### Masters from OrderBeat (roadmap 3)
- [x] New customer created in OrderBeat appears in Tally under Sundry Debtors with
      state, address, PIN and mobile (Bhavya Enterprises, 13 Dec 2026). TallyPrime
      keeps the state and address in dated lists and ignored the old fields; fixed.
- [ ] The same for a customer with a GSTIN (sent the same way, not yet seen in Tally).
- [x] Credit limit sign is right (we send a negative CREDITLIMIT for debtors).
- [x] New item appears with base + alternate unit, HSN and GST rate 9 + 9 / 18.
      TallyPrime names the tax heads CGST, SGST/UTGST, IGST and ignored the old
      names; fixed.
- [ ] The item's standard selling price in Tally.
- [x] Stock group that does not exist in Tally is created first.
- [ ] Item with three units (e.g. Pcs, Box = 12 Pcs, Case = 12 Box) created from
      OrderBeat: Tally gets "Box of 12 Pcs" and "Case of 12 Box of 12 Pcs" as
      compound units and the item's base unit is the Case compound. An order for
      1 Case 3 Box 5 Pcs shows the right quantity, and the rate per Box is right.
- [ ] Same three-unit item when "Box of 12 Pcs" already exists in Tally under
      another name: the existing unit is reused, not duplicated.
- [ ] Creating a customer whose name already exists in Tally links it (no
      duplicate, status turns "In Tally").
- [ ] Order for a new customer waits in the outbox, then posts after the customer
      is created.
- [x] After a MISSING_MASTER halt, fixing the customer in Tally, Retry and Resume
      sends the order (Bhavya Enterprises, 13 Dec 2026). The refusal used to stay
      listed after the order went through; it now closes.

## Needs a phone (mobile app)
- [ ] Cart steppers per unit (Case / Box / Pcs), totals match the server's order
      total to the paisa.
- [ ] Offline order with units queues and posts later with the same amounts.
- [ ] New customer by a rep shows "Waiting for approval" when approval is on, and
      "Being added to Tally" otherwise.
- [ ] Saving a customer with an existing name shows a clear message.

## Web
- [ ] Order form: a quantity box per unit; button shows "2 Case 3 Box".
- [ ] Items list shows rate per unit and the unit ladder in the detail panel.
- [ ] Parties/items show "Updating Tally", "Needs approval" (Approve), "Tally
      error" (Retry) and the buttons work.
- [ ] Admin → Field policies: "Approve customers added by reps" saves and applies.

## Two-way editing (roadmap 4)
- [ ] Rename a customer in OrderBeat: Tally ledger is renamed (ALTER by old name), not duplicated.
- [ ] Change credit limit in OrderBeat and in Tally before the next sync: record shows
      "Needs review" and the Sync Center offers both values; both choices work.
- [ ] Change phone in Tally only: OrderBeat picks it up; GPS/area in OrderBeat unchanged.
- [ ] Change item GST rate in OrderBeat: Tally gets a new GST entry from today; old
      invoices keep the old rate.
- [ ] Rep cannot change GSTIN / credit limit (403); office can.

## Field sales foundation (roadmap 5-18)
- [ ] Price list: put a customer on "Wholesale" with a lower rate + discount; phone cart
      total, order total and Tally voucher amount all match.
- [ ] Scheme limited to a price list applies only to those customers.
- [ ] Return recorded on the phone (online and offline) shows in the shop's brief and
      lowers its usual quantity next day.
- [ ] Partial delivery (POST /v1/vouchers/{id}/delivery) marks the order PARTIAL and the
      next suggestion subtracts the undelivered quantity.
- [ ] Substitute: set rep B to cover rep A today; B's plan includes A's shops, "covering
      for" shows A, and B's orders on A's shops count in A's KPIs.
- [ ] Tally history import (Field sales → Tally history): status moves REQUESTED →
      RUNNING → DONE; lines map to customers/items; compound quantities convert right;
      check against a real Tally company's sales register totals.
- [ ] Overnight plan builds after 02:30 IST (check server log "[PLAN] built N rep plans").
- [ ] Phone: Beat tab shows today's plan offline after a morning sync; "Use suggested
      cart" fills sensible packs; "Not relevant" removes the line and is recorded.
- [ ] Shop with no history shows "Popular nearby" with the area name.
- [ ] Search "tata tea 500", "parle g", a misspelt name: right item first (web and phone).
- [ ] Hindi switch on the phone; text fits on a small screen.
- [ ] Bootstrap/plan responses are gzip-compressed (check size on a budget phone/network).
- [ ] KPIs: admin picks KPIs; Field sales page and phone plan show them; targets shown
      where set.
- [ ] Suggestions report: pilot vs others numbers look right after a few days of use.

## AI fixes and Version 2 (roadmap 19-26)
- [ ] Replace the synthetic order messages in backend/internal/orderparse/testdata with ~100
      real (anonymised) rep/retailer messages; check accuracy and that no line is
      confident-but-wrong.
- [ ] Order reader with a model configured: messy Hindi-script message gets tidied, 1 credit
      charged only when the model ran; without a model nothing is charged.
- [ ] Picking an unclear item/shop teaches an alias; the same words work next time.
- [ ] Receipt reader: no shop named -> asks; "15k upi" reads ₹15,000 UPI; bills matched.
- [ ] Phone voice typing (Gboard mic, Hindi/Hinglish) -> "Read order" fills the cart.
- [ ] Reorder link: WhatsApp opens with the link; retailer page on a budget phone; order lands
      credited to the shop's rep, goes to Tally; second order within 10 minutes refused.
      Set PUBLIC_WEB_URL in production.
- [ ] Brief: slow-payer warning and "Collect ₹X: oldest bill…" on real receivables.
- [ ] Outlet health, day summary and team digest numbers on real data; WhatsApp share.

## Version 3 (roadmap 27-38)
- [ ] Rep discount above the admin limit sends the order for approval; margin shows when
      Tally has a standard cost (agent now reads STANDARDCOST).
- [ ] Minimum order value refuses small orders with a clear message.
- [ ] Cancel / edit an order before it reaches Tally; refused once synced; reserved batch
      stock is released.
- [ ] Best scheme: with several slabs reached, the most valuable one applies.
- [ ] Credit hold on a customer sends every order to approval; shops in one owner group share
      the credit limit and show each other in the brief.
- [ ] Launch: likely buyers make sense; targeted shops see "New launch" lines; tracking per rep.
- [ ] Near-expiry batches appear in plans of shops that buy the item.
- [ ] Festival calendar: enter Diwali etc.; suggestions rise before it by last year's change;
      stocking advice shortfalls look right.
- [ ] Shelf photo (needs Anthropic key): low/empty items recognised and added; 2 credits.
- [ ] No-order reasons from the phone show in the report and day summary.
- [ ] Visit checks and data checks: review flags with a manager on real data.
- [ ] Two phones on one login: heartbeat warning appears on the second phone; at-risk list.

## Tally add-on (.tcp) full sync

Needs TallyPrime Developer and a test company. Nothing in `tdl/orderbeat_sync.tdl`
has been compiled or run yet; first make it build, then go down this list.

Setup and gate
- [ ] `.tdl` compiles to `.tcp` in TallyPrime Developer without errors (fix syntax first).
- [ ] Gateway of Tally shows **OrderBeat**; Settings (Alt+S) saves URL, workspace code and
      agent token per company, and the add-on connects with just those three.
- [ ] Wrong workspace code, or a token from another workspace, is refused (status says so).
- [ ] Sync Now with no token/workspace code says what to fill in, and does not call OrderBeat.
- [ ] Timer: with auto sync on, runs start by themselves every N minutes after opening the company;
      no message boxes pop up during automatic runs.
- [ ] Upload a newer build in Super-Admin and promote it: within a minute the add-on shows
      **SYNC PAUSED** with the reason, Sync Now refuses, and Sync Center shows the pause.
      Install the new `.tcp` (with matching `OBTDLVersion`): sync resumes.
- [ ] An add-on built without bumping `OBTDLVersion` stays paused (expected; README warns).
- [ ] Change interval / auto sync / voucher types in Sync Center: Tally's OrderBeat screen
      shows the new values within a minute, without a restart. Restart Tally: values persist.

OrderBeat → Tally
- [ ] New simple unit and compound units (three-unit item) are created before the item.
- [ ] New stock group is created before the item.
- [ ] New customer: group, address lines, state, mobile, GSTIN/registration type,
      credit limit (shows as Dr limit), bill-wise on.
- [ ] Customer that already exists in Tally is linked, not duplicated.
- [ ] Customer edited in OrderBeat (incl. rename) is altered in Tally; rename to a taken
      name fails with a clear reason.
- [ ] Customer's address edited in OrderBeat: Tally's address is replaced with the new
      lines (not appended to the old ones). If `Reset Value : Address` does not compile or
      does not clear the list, this is the line to fix in `OBSaveLedger`.
- [ ] New item: base/alternate units, GST rate split CGST/SGST/IGST, HSN, selling price.
- [ ] Item edit renames and updates GST/price from today, units untouched.
- [ ] Order: voucher type from settings, date, number, party, every line's quantity text
      ("1 Case 2 Box"), rate per unit, amount; sales and GST ledgers; totals match OrderBeat.
- [ ] Receipt: party credit with Agst Ref bill allocation, cash vs bank ledger by payment mode.
- [ ] Order for a customer/item/ledger missing in Tally fails with "X does not exist in Tally",
      lands in the DLQ, and orders pause (same as with the LAN agent); later orders in the
      run are not attempted.
- [ ] Order dated outside the books period fails with the "did not accept" reason.
- [ ] Run Sync Now twice quickly, or kill Tally after posting before the result is sent:
      no second copy of the voucher (the OrderBeat Ref check), and OrderBeat ends up Synced.

Tally → OrderBeat
- [ ] Customer created/edited in Tally under an included group appears/updates in OrderBeat.
- [ ] Item created/edited in Tally appears/updates (units, group, HSN).
- [ ] Sales order entered in Tally reaches OrderBeat's sales-order stream; an OrderBeat order
      edited in Tally is matched by its reference.
- [ ] First sync on a large company: 500 per stream per run, the rest on following runs,
      Tally stays usable while it runs.

Results and history
- [ ] Sync Center → Tally add-on lists each run (automatic / Sync Now), counts, and per-record
      results with Tally's reasons; status shows Online and the installed version.
- [ ] A run cut short (Tally closed mid-run) shows as Abandoned on the next start.

## Demo workspace (ff0be83)
- [ ] After deploy + migration 026: super-admin → Onboard tenants → Reset demo; toast shows counts; DEMO appears in tenant list.
- [ ] Signed out, sign-in page → "Try the demo" → each of the 6 people opens; demo banner shows; Overview, Orders, Payments, Customers have data dated to this month.
- [ ] As Meera (admin): two orders wait for approval; approving works. Adding a user, revoking a device, Tally add-on settings → "not available in the demo workspace".
- [ ] As Amit (field rep): today's plan has suggestions; placing an order works.
- [ ] Requesting an OTP for +91-00000-00001 on the normal sign-in is refused with the demo message.
- [ ] Next morning: data rebuilt, earlier test orders gone, visitors signed out.
- [ ] Phone width: /sandbox cards and the demo banner fit.

## More input fields and GST checks (migration 027, TDL add-on 13.29.0)
- [ ] After deploy, `make migrate` (or the upgrade script) applies 027; Customers and Items load.
- [ ] Customers → New customer: typing a GSTIN fills in the state and PAN; a GSTIN from another state shows the error under the field; PIN takes 6 digits only; phone shows the number keypad on a phone.
- [ ] Edit a customer: address, PIN, email, contact, PAN, GST registration and credit days save. As a field rep, the PAN, GST and credit fields are not shown.
- [ ] Items → New item at 0% GST: saved as 0% (was turned into 18% before). After sync, the stock item in Tally shows Taxability Exempt.
- [ ] Item barcode: typing or scanning the barcode in the item search or the order form finds the item.
- [ ] Cost price is visible to admin/accountant/sales manager only.
- [ ] New order with deliver-by date, PO and note: shown in the order drawer and the print view; after sync the Tally voucher narration reads "PO … · Deliver by … · note".
- [ ] Record payment by cheque: cheque no. required; after sync the Tally receipt narration shows "Cheque … dated …, bank". UPI reference shows as "Ref …".
- [ ] After sync (LAN agent and TDL add-on 13.29.0 both): the Tally ledger has address lines, PIN, email, contact, PAN (Income Tax No.) and GST registration type (Composition when set).
- [ ] Print an order for a customer in another state: the print view shows an IGST column instead of CGST/SGST, plus HSN per line and the customer's address and place of supply.
- [ ] Phone app: Add customer form has labels, number keypads for mobile and PIN, and saves the rep's GPS; Collect payment offers UPI / Cash / Cheque with the cheque number required.
- [ ] Build and upload TDL 13.29.0 in Super-Admin OTA before testing the add-on path.

## Tally fields (migration 028, TDL add-on 13.30.0)
Tested only against a pretend Tally, so each of these needs a real TallyPrime.

LAN connector
- [ ] Tally fields → Find custom fields, in a company with a TDL that adds fields: each field filled
      in on one of the last 500 changed customers or items is listed, with its name and a sample.
      (Assumes Tally exports custom fields as `<UDF:NAME.LIST DESC= TYPE= INDEX=>` for NATIVEMETHOD *.)
- [ ] Find custom fields on a big company does not hold Tally up for long.
- [ ] Switch a custom field to From Tally: after the next sync, customers or items that were NOT
      changed in Tally also have the value.
- [ ] Each standard field read From Tally fills in: PIN code, email, contact person, PAN, credit days,
      MRP, brand (stock category), barcode (part no.). A wrong Tally name just leaves it empty.
- [ ] Custom field Both ways: edit it in OrderBeat; Tally shows the new value and no other field changed.
- [ ] Switch a field off, edit the record in both: neither side changes the other, nothing is blanked.
- [ ] Items and customers with "Not Applicable" values still sync (Tally puts a character in them
      that is not valid XML; the connector now removes it).
- [ ] Items with a standard price arrive. If Tally sends it as "10.00/Pcs", the connector cannot read
      the number and skips that whole batch of items (an older problem, seen in the code).

Add-on
- [ ] `tdl/tests/custom_field_test.tdl`: run it and note which of tests B, C and D work.
- [ ] 13.30.0 compiles. Contact, email, PIN, PAN, credit days and brand arrive when switched on.
- [ ] A newer build not marked Required: the older add-on keeps syncing. Marked Required: it pauses.

## Automated since Dec 2026
Most API-level items above are now covered by `./scripts/e2e.sh` (see the runbook). Still manual: real TallyPrime behaviour (the add-on running inside Tally, real error messages), the phone app on a device, printing, SMS/email delivery.

Every push to any branch runs all of it on GitHub. To run it here: `./scripts/verify.sh`
(unit tests) and `./scripts/e2e.sh --browser` (API and browser tests). Both use
throwaway databases. A plain `go test ./...` uses your dev database and adds test
orders to it.

The browser tests (`apps/web/e2e/`) do these at desktop and phone size. Where an
item above also mentions Tally or a real phone, only that part is left to check:
- every menu page opens cleanly for each role; sign-in; the demo page
- place, print and cancel an order; CGST/SGST or IGST by the customer's state
- an order over the credit limit waits; a manager approves it and the rep cannot
- record a UPI or cheque payment
- add a customer; edit one; a rep does not see GSTIN, PAN and credit limit
- add an item at 0% and 40% GST
- search finds records beyond the first page; the search box opens a customer
- a half-filled side panel asks before it closes
- the live map: pins, popups, and leaving it mid-zoom
- an expense claim and its approval; team chat; the shop's reorder link

## Invoices made in OrderBeat: check in a real Tally (LAN connector)
Set up: a voucher type "OrderBeat Sales" (type Sales, numbering Manual, prevent
duplicates), then Invoice settings > In OrderBeat.
- [ ] An order placed after switching arrives in Tally with its order number
- [ ] Its invoice arrives under "OrderBeat Sales", keeps its OB number, and opens as an item invoice
- [ ] The order is no longer pending in Tally's sales order outstandings (part billed: the rest is)
- [ ] GST, HSN summary and place of supply are right, for a customer in the same state and in another
- [ ] Stock goes down once; the customer owes the invoice amount against the invoice number
- [ ] The main godown is called "Main Location"; if it was renamed, note what Tally says
- [ ] A customer's state in Tally arrives in OrderBeat
- [ ] Ordinary Tally sales do not appear as orders in OrderBeat

## Reading from Tally: check in a real Tally (LAN connector)
- [ ] First connection reads every customer under Sundry Debtors and every item, without Tally hanging
- [ ] Vouchers read include those outside the period shown in Tally (Alt+F2); if not, the request needs SVFROMDATE/SVTODATE
- [ ] A customer who owes shows a positive balance due; one in credit a negative one
- [ ] Stock matches Tally, for a compound unit and for negative stock
- [ ] HSN, GST rate, price and mobile number arrive
- [ ] An invoice made in Tally against an OrderBeat order marks it billed; cancelling it there reopens the order
- [ ] Deleting a voucher in Tally: OrderBeat cannot see this and keeps showing it
- [ ] An order or invoice from OrderBeat does not come back as a second one

## Credit notes: check in a real Tally
- [ ] Arrives under "Credit Note", numbering set to Manual, against the right invoice; stock and balance go back up/down

## Files: check in a real Tally
- [ ] `agent-lan export` file imports under Import > Transactions / Masters (orders and new customers in one file)
- [ ] Importing the same file twice does not make two orders
- [ ] `agent-lan import` reads Tally's own XML export of masters and of transactions

## Phone app: needs a new build
- [ ] Order fields show and save, online and offline; "Confirm and make invoice"

## December 2026 build: check in a real Tally (migrations 032-035, add-on 13.31.0)
Connector
- [ ] Customers' addresses and PIN codes arrive; editing one in OrderBeat updates Tally
- [ ] Price levels arrive as price lists with the right rates; a rate with a future date starts that day
- [ ] Stock by godown and batch matches Tally (the request for it is a guess: collection type Batch)
- [ ] An invoice takes the right godown and batch out of Tally's stock
- [ ] Order fields > Find fields in Tally lists a custom field filled in on an order; its value goes both ways

Add-on 13.31.0
- [ ] It compiles. Orders and receipts still arrive as before
- [ ] An invoice opens as an item invoice: order number, godown, sales ledger, GST and balance are right
- [ ] A credit note is set against its invoice; stock and balance go the right way
- [ ] `orderbeat_fields.tdl` loads, and a custom field's value arrives

## E-invoices: check with a ClearTax test account
- [ ] Get IRN works in test mode. Is the token in the account the one the service wants, and how long does it last?
- [ ] A government QR app reads the printed code
- [ ] E-way bill; cancelling an IRN; a refusal shows the portal's reason
- [ ] The downloaded file uploads to the portal
- [ ] An invoice with an IRN made here does not get a second one from Tally: turn e-invoicing off for that voucher type

## More fields: check in a real Tally (migration 036)
Connector
- [ ] Find fields lists Tally's own fields with a value (such as a fax number or a description); one switched to From Tally arrives
- [ ] It does not list fields that are lists of several values, or Tally's bookkeeping

Add-on 13.31.0 with `orderbeat_fields.tdl`
- [ ] The file loads with an order field in it. If Tally refuses `Delete : Compute : OBExtras`, note what it says
- [ ] An order entered in Tally with that field filled in shows the value in OrderBeat

Web
- [ ] A required list field on customers shows as a list in the edit panel and cannot be left empty
- [ ] Line fields on the order form, the order panel and the print; payment fields on Record payment

## Invoice fields: check in a real Tally (migration 037)
- [ ] An invoice field set to Read it from Tally: an invoice entered in Tally with it filled in shows the value on that invoice, not on its order
- [ ] Set to Send it to Tally: an OrderBeat invoice arrives in Tally with it filled in

## Checked on a real TallyPrime (13 Dec 2026, read only)
- [x] Customer and item names read (Tally puts them in the NAME attribute; fixed)
- [x] Stock by batch and godown (Tally lists batches only per item; fixed), expiry read as text
- [x] Find fields no longer offers Tally's own flags, tax settings and IDs
- [x] A sales order sent to Tally (Test Company, order 1, reference OB-TEST-1, safe to delete) and read back. Tally needed the order's number and due date (as a day number) on each line, and reports a refusal only as "exceptions"; both fixed
- [x] A sales order with GST ledgers: done in Bhavya Enterprises, see below
- [x] An invoice sent into Bhavya Enterprises ("Sales Invoice" type, OB-TEST-INV-1, safe to delete), billing order 41: accepted first time, our number kept, 2 Box taken from batch Aug2/26 (200 to 198), bill OB-TEST-INV-1 as New Ref, CGST and SGST on their ledgers, order number on the line; read back correctly
- [ ] In Tally's Sales Order Outstanding report, order 41 shows as fully billed (not readable over XML)
- [ ] An invoice into a voucher type that numbers itself ("Sales", Automatic): Tally may replace OrderBeat's number
- [x] A cash receipt sent into Bhavya Enterprises (OB-TEST-RCPT-1, safe to delete) against bill OB-TEST-INV-1. It was first saved as a Sales voucher: Tally ignores the VCHTYPE attribute and needs VOUCHERTYPENAME, now sent. Re-sent with the same id, it became a Receipt; read back correctly
- [ ] In Tally, test limited's bill OB-TEST-INV-1 shows as settled (not readable over XML)
- [ ] A bank or UPI receipt (needs the bank ledger mapped; this company's is "Bank Account")
- [x] A credit note sent into Bhavya Enterprises ("Sales Return" type, safe to delete) taking back 1 Box of OB-TEST-INV-1: accepted first time, 1 Box back into batch Aug2/26, ₹118 credited against the invoice's bill, sales and both taxes reversed; read back correctly
- [ ] Tally gave the credit note its own number (6) instead of OB-TEST-CN-1, although "Sales Return" is set to no numbering, the same as "Sales Invoice", which kept ours. Find out why in Tally (Alter Voucher Type, Sales Return, numbering) before credit notes go live: the number is the legal one
- [x] After saving, the connector asks Tally for the voucher (by the id in Tally's answer) and reports Tally's id and number: checked on the real Tally, the invoice came back as OB-TEST-INV-1 and the credit note as 6
- [x] With the new connector, a credit note into "Sales Return" shows the warning on the credit note and on the sync screen, and reading it back from Tally does not add a second credit note (CN/26-27/00001 saved as 7; listed once)

## Checked on a real TallyPrime with a full company (13 Dec 2026, read only)
- [x] 129 ledgers (83 customers, 37 with GSTIN), 1,728 items, 13 units, 24 orders, 80 sales, 248 receipts, 2 sales returns: all read without errors
- [x] Items kept without a unit ("Not Applicable") now sync with no unit
- [x] Find fields looks at customers only, and skips opening balances, tax rates and other set-up
- [x] Batches: 1,711 items kept by batch take about a minute to read in full, so each cycle reads only items whose stock changed plus 60 others in turn (at most 400)
- [x] An order with GST sent into Bhavya Enterprises (order 41, reference OB-TEST-GST-1, safe to delete): accepted first time, with CGST and SGST on their ledgers, place of supply, godown and order number; read back correctly

## Full run through OrderBeat into Bhavya Enterprises (13 Dec 2026)
Local OrderBeat, the real connector and the real Tally, all made in OrderBeat:
- [x] Whole company read in: 85 customers, 1,728 items, orders, invoices, receipts and credit notes matching Tally's counts. Two items whose long names start alike (APTAMIL ... BIB and TIN) used to become one item and 13 items were lost; fixed
- [x] Batches: the first read now takes every item (about 5 minutes for this company) so invoices can be billed from any batch; afterwards only changed items plus 60 others are read
- [x] New customer "OrderBeat Live Test Shop" and item "OrderBeat Live Test Item" (group "OrderBeat Test") created in Tally from OrderBeat
- [x] Order SO/26-27/00001 for test limited (Tally numbered it 42), invoice OBT/26-27/00001 from batch Aug2/26, cash receipt RCT/26-27/00001 against it, credit note CN/26-27/00001 for 1 Box (Tally numbered it 7): all saved, and reading Tally back added no duplicates
- [x] Orders made between midnight and 5:30 am were dated the day before (server used UTC); now India's date
- [x] Invoice OBT/26-27/00002 for testing enterprises (Karnataka): IGST 18% on "IGST 18.00%", place of supply Karnataka
- [x] Order SO/26-27/00003 for a customer missing in Tally: refused, sync stopped, shown with Tally's reason; went through (as 44) after the fix, Retry and Resume
- [x] Bhavya keeps tax ledgers per rate (2.5% and 9%). Ledgers can now be set per GST rate (Invoices, Ledgers in Tally); the connector reported Bhavya's 24 sales and tax ledgers and Fill in from Tally chose Sales @5%, OUTPUT CGST 2.5%, OUTPUT SGST 2.5%, IGST 5.00% for 5% and Sales Exempt for 0%
- [x] An invoice with a 5% and an 18% item in Bhavya Enterprises (OBT/26-27/00003 for test limited, from order SO/26-27/00004, Tally no. 45; safe to delete): accepted first time; Testing Purpose Item on Sales @18% with OUTPUT CGST/SGST 9%, REAL APPLE DRINK 1 LTR (batch 2026/108) on Sales @5% with OUTPUT CGST/SGST 2.5%; read back correctly
- [ ] Three purchase ledgers in Bhavya sit under Sundry Debtors and show up as customers
