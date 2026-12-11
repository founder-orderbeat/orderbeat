# Tally sync and invoicing: what we agreed to build

Status as of 11 December 2026. Nothing marked done has been tried in a real
TallyPrime yet; see [MANUAL_TEST_BACKLOG.md](MANUAL_TEST_BACKLOG.md).

## Done

### Fields
- [x] Tally fields page: each company sets a field to Off, From Tally, To Tally or Both ways
- [x] A company's own (TDL) fields: find them in Tally, or add one by name; rename; link to an OrderBeat field
- [x] See where OrderBeat and Tally differ before letting OrderBeat change Tally
- [x] Switching a field on reads the records from Tally again
- [x] One add-on file (`.tcp`) for every customer

### Invoices
- [x] Each company chooses where invoices are made: in Tally (default) or in OrderBeat
- [x] Make an invoice from an approved order
- [x] Bill part of an order; bill the rest later, or close it
- [x] OrderBeat's own number series (`OB/26-27/00001`); numbers are never reused
- [x] Salespeople may make invoices, if the admin allows it ("Place and make invoice"); credit and discount approval still applies
- [x] An order cannot be billed twice, and a billed order cannot be cancelled
- [x] Cancel an invoice; mark an order as already billed in Tally; reopen it
- [x] Invoices go to Tally after their order, naming the order, under a voucher type the company chooses
- [x] Printed tax invoice with order number and paise
- [x] Reports count an order and its invoice as one sale

### Fixes
- [x] Customers read from Tally were all saved as Karnataka, which charged the wrong GST
- [x] Every Tally voucher was read in as a sales order; now only sales orders are
- [x] Orders read from Tally had no customer or date
- [x] Balance due: read every five minutes, with the right sign
- [x] A price like `10.00/Pcs` made the connector skip that batch of items
- [x] HSN code, GST rate and mobile number are read wherever Tally keeps them
- [x] A newly connected company missed older Tally records, and items outside "Finished Goods"
- [x] An edited order that could not be placed again was put back as approved, even if it had been waiting for approval

### Reading from Tally (connector)
- [x] Invoices, payments and credit notes made in Tally; their orders show as billed (or part billed)
- [x] Stock. Available = Tally stock − orders of the last 30 days not yet billed − OrderBeat invoices not yet in Tally. Shown as information; it does not block an order
- [x] More fields to switch on: landline, country, price level, opening balance, notes; description, opening stock and rate

### Credit notes
- [x] Take back all or part of an invoice made in OrderBeat; goes to Tally against that invoice

### Order fields
- [x] A company's own fields on orders: text, number, date, yes/no or a list; required; hidden from salespeople; printed
- [x] Rules without code: send for approval, or refuse the order, when a field has a value or is above a number
- [x] On the web and the phone; shown on the order's invoice too

### Phone app
- [x] "Confirm and make invoice", when the company allows it (needs a new build of the app)

### Connecting to Tally
- [x] File export and import, for customers who allow neither a port nor an add-on
- [x] Set-up guide: [TALLY_SETUP.md](TALLY_SETUP.md)

## Later

### Invoices
- [ ] Third choice, **Both**: invoices in Tally and in OrderBeat. OrderBeat checks with Tally before billing ("Waiting for Tally"). Add it to `invoicePlaces` in `backend/internal/httpapi/invoicing.go`
- [ ] E-invoice (IRN) and e-way bill: needs an account with a GST Suvidha Provider (GSP)
- [ ] OrderBeat invoices for companies that sync through the add-on: needs a real Tally to build against
- [ ] Reports that take credit notes off sales

### Stock
- [ ] Batches and godowns

### Data from Tally
- [ ] Customer's address from Tally; price lists; rates by date

### Fields
- [ ] "Find fields" also lists Tally's standard fields, to pick from
- [ ] Order fields sent to and from Tally; fields on order lines and payments
- [ ] Types and required for customer and item fields
- [ ] Use a field as a discount, or to fill in another
- [ ] A review screen when both sides changed the same field
- [ ] Custom fields through the add-on
