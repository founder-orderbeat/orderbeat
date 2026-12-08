# Manual test backlog

Manual testing is on hold. Every check that needs a person, a real Tally company,
a phone or the full test run goes here, so nothing is lost. Tick items off as they
are done; add new ones at the bottom of the right section.

Last updated: 2026-12-08 (branch `feat/v1-units`).

## Automated run (on a Mac with Postgres)

- [ ] `./scripts/verify.sh` passes on `feat/v1-units` (Go build, vet, tests incl.
      `TestMastersToTallyAndOrdersInUnits`; web and mobile typecheck; mobile tests).
      Note: the Go server code on this branch has only been type-checked, never
      compiled with its real dependencies.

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
- [ ] New customer created in OrderBeat appears in Tally under Sundry Debtors with
      GSTIN, state, address, mobile.
- [ ] Credit limit sign is right (we send a negative CREDITLIMIT for debtors).
- [ ] New item appears with base + alternate unit, HSN, GST rate (CGST/SGST/IGST)
      and the standard selling price.
- [ ] Stock group that does not exist in Tally is created first.
- [ ] Creating a customer whose name already exists in Tally links it (no
      duplicate, status turns "In Tally").
- [ ] Order for a new customer waits in the outbox, then posts after the customer
      is created.
- [ ] After a MISSING_MASTER halt, creating the master and resuming from Sync
      Center clears it.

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
