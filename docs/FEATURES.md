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

## Bugs still to fix
- [ ] Orders read from Tally by the LAN connector have no customer or date
- [ ] Balance due is updated only when the customer is edited in Tally, and its sign may be reversed
- [ ] A price written like `10.00/Pcs` makes the connector skip that batch of items
- [ ] HSN code, GST rate and mobile number may be missed, depending on where Tally keeps them

## Later

### Invoices
- [ ] Third choice, **Both**: invoices in Tally and in OrderBeat. OrderBeat checks with Tally before billing ("Waiting for Tally"). Add it to `invoicePlaces` in `backend/internal/httpapi/invoicing.go`
- [ ] Read invoices and payments made in Tally, and mark the orders billed
- [ ] Credit notes
- [ ] E-invoice (IRN) and e-way bill
- [ ] OrderBeat invoices for companies that sync through the add-on
- [ ] Make invoices in the phone app

### Stock
- [ ] Stock from Tally. Available = Tally stock − orders not yet billed − OrderBeat invoices not yet in Tally
- [ ] Batches and godowns

### More data from Tally
- [ ] Customers: address, PIN, state, country, contact, phone, email, GST details, price level, opening and closing balance, credit limit and days
- [ ] Items: description, units, cost, price, MRP, price lists, GST and HSN, opening and closing stock, opening rate, batches
- [ ] Invoices and payments: number, date, due date, customer, amount, narration, type
- [ ] Groups, voucher types and the stock summary

### Fields
- [ ] "Find fields" also lists Tally's standard fields, to pick from
- [ ] Fields on orders, order lines, invoices and payments (such as Vehicle No)
- [ ] Field types (text, number, date, yes/no, list), required fields, and who may fill them in
- [ ] Show a field in lists, in the phone app and on printed orders
- [ ] What a field does, without code: show, fill in, use as a discount, warn or block an order, send for approval
- [ ] A review screen when both sides changed the same field
- [ ] Custom fields through the add-on

### Connecting to Tally
- [ ] File export and import, for customers who allow neither a port nor an add-on
- [ ] Set-up guide: connector on the Tally PC, port 9000 closed to other computers
