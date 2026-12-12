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

### E-invoices and e-way bills
- [x] IRN, signed QR on the print, e-way bill and cancelling, through the company's own ClearTax account. Not tried against the real service
- [x] Without an account: download the invoice's file for the government portal

### Stock, prices and addresses from Tally (connector)
- [x] Stock by godown and batch; invoices take the batch that expires first, or the one chosen
- [x] Customers' addresses, price levels as price lists, and rates that start on a date

### Conflicting edits
- [x] A screen showing OrderBeat's and Tally's values side by side, to keep one or the other

### Add-on
- [x] Invoices and credit notes made in OrderBeat (add-on 13.31.0)
- [x] A company's own fields, read through a small second file made by OrderBeat

### Reports
- [x] Credit notes are taken off sales

### More fields (migration 036)
- [x] Order fields read from Tally through the add-on's fields file (add-on 13.31.0)
- [x] Find fields also lists Tally's own fields (connector); they are read only
- [x] Types (text, number, date, yes/no, list) and required for a company's own customer and item fields
- [x] Order fields on each line of an order, and on payments; a line's value can send the order for approval
- [x] Tally's own number for each voucher OrderBeat sends (migration 038); invoices and credit notes saved under another number are flagged on the voucher and the sync screen, and Tally's copy is still matched to OrderBeat's
- [x] Invoice fields (migration 037), such as LR number: filled in when making the invoice, printed with the order's fields, kept in Tally through the connector

### Order fields
- [x] A company's own fields on orders: text, number, date, yes/no or a list; required; hidden from salespeople; printed
- [x] Rules without code: send for approval, or refuse the order, when a field has a value or is above a number
- [x] Kept in step with a custom field on Tally's orders (connector)
- [x] On the web and the phone; shown on the order's invoice too

### Phone app
- [x] "Confirm and make invoice", when the company allows it (needs a new build of the app)

### Connecting to Tally
- [x] File export and import, for customers who allow neither a port nor an add-on
- [x] Set-up guide: [TALLY_SETUP.md](TALLY_SETUP.md)

## Later

### Invoices
- [ ] Third choice, **Both**: invoices in Tally and in OrderBeat. OrderBeat checks with Tally before billing ("Waiting for Tally"). Add it to `invoicePlaces` in `backend/internal/httpapi/invoicing.go`
- [ ] Send the IRN to Tally with the invoice; cancel an e-way bill from OrderBeat

### Fields
- [ ] Use a field as a discount, or to fill in another
- [ ] Changing a custom field in Tally through the add-on (it only reads them). Needs a real Tally: whether a second TDL file can add steps to the add-on's own
- [ ] Line and payment fields on the phone app (the web has them; phones send none, so required ones are not asked for there)
- [ ] Find fields for the add-on (today it is the connector that looks)
