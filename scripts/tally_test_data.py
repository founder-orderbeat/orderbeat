#!/usr/bin/env python3
"""Fill a TallyPrime test company with data for trying OrderBeat's sync.

Talks to Tally's XML port (F1 > Settings > Connectivity: port 9000), so it can
run from any computer that reaches the Tally computer. Uses only Python's own
library.

    python3 scripts/tally_test_data.py --tally http://192.168.29.234:9000 --company Test-Sync

What it creates (everything named so it is plainly test data):
  units        Pcs, Box, Case, Bag
  groups       stock groups Biscuits, Staples, Beverages, Dairy, Personal Care;
               customer group "Retail Customers" under Sundry Debtors
  ledgers      Sales @5%, @12%, @18%, Sales Exempt; Output CGST / SGST at 2.5,
               6 and 9%, Output IGST at 5, 12 and 18%; HDFC Bank; Round Off
  customers    8, in Bihar and four other states, with and without GSTIN,
               two with credit limits, two in "Retail Customers", two with an
               opening bill outstanding
  items        11 at 0, 5, 12 and 18% GST, with HSN codes, a selling price and
               Box/Case packs; 8 kept by batch with expiry dates (one about
               to expire), 2 without batches, 1 with no stock
  vouch. types "OrderBeat Invoice" and "OrderBeat Credit Note", numbered by
               hand, for invoices made in OrderBeat
  vouchers     3 sales orders, 4 sales invoices (CGST/SGST and IGST, mixed
               rates), 2 receipts against invoices, 1 credit note

Run it again to bring the data back: masters that exist are left as they
are (--update rewrites them), and vouchers carry fixed ids, so Tally updates
them instead of adding copies. Voucher dates are counted back from today (--today to fix them).

The company must exist (Tally cannot create one over XML) and have GST and
batches with expiry dates turned on (F11). Never point this at a real company.
"""

import argparse
import datetime as dt
import html
import re
import sys
import urllib.error
import urllib.request
import zlib

# ---------------------------------------------------------------- the data

HOME_STATE = "Bihar"  # the test company's state: same state pays CGST + SGST

STATE_CODES = {"Bihar": "10", "Uttar Pradesh": "09", "West Bengal": "19", "Jharkhand": "20", "Karnataka": "29"}

UNITS = ["Pcs", "Box", "Case", "Bag"]
STOCK_GROUPS = ["Biscuits", "Staples", "Beverages", "Dairy", "Personal Care"]
CUSTOMER_GROUP = "Retail Customers"

# name, GST rate, HSN, group, base unit, (pack unit, base units per pack), price per base unit,
# batches [(batch, expiry or None, qty in base units)], or a plain opening qty when not by batch.
ITEMS = [
    ("Test Marie Biscuit 200g", 18, "19053100", "Biscuits", "Pcs", ("Box", 12), 30,
     [("MB-2611", "2027-03-31", 240), ("MB-2612", "2027-06-30", 120)]),
    ("Test Cream Biscuit 100g", 18, "19053100", "Biscuits", "Pcs", ("Box", 24), 20,
     [("CB-2611", "2027-02-28", 300)]),
    ("Test Basmati Rice 5kg", 5, "10063020", "Staples", "Bag", None, 450,
     [("RICE-2610", "2027-12-31", 50)]),
    ("Test Wheat Atta 10kg", 5, "11010000", "Staples", "Bag", None, 380,
     [("ATTA-2611", "2027-01-31", 40)]),
    ("Test Green Tea 25 Bags", 5, "09021010", "Beverages", "Pcs", ("Box", 10), 150,
     []),  # no stock, to see an item that cannot be billed
    ("Test Mango Drink 1L", 12, "22029920", "Beverages", "Pcs", ("Case", 12), 90,
     [("MD-2611", "2027-04-30", 144)]),
    ("Test Pure Ghee 1L", 12, "04059020", "Dairy", "Pcs", ("Case", 12), 650,
     [("GH-2610", "2027-08-31", 48)]),
    ("Test Packaged Water 1L", 18, "22011010", "Beverages", "Pcs", ("Case", 12), 20,
     [("PW-2612", "2027-12-31", 240)]),
    ("Test Fresh Milk 500ml", 0, "04011000", "Dairy", "Pcs", None, 28,
     [("MILK-2612", "SOON", 60)]),  # expires a week from today
    ("Test Bath Soap 100g", 18, "34011190", "Personal Care", "Pcs", ("Box", 12), 40, 200),
    ("Test Toothpaste 150g", 18, "33061020", "Personal Care", "Pcs", ("Box", 12), 95, 120),
]

# name, state, city, PAN (None = unregistered), credit limit, group, opening bill amount
CUSTOMERS = [
    ("Test Sharma Kirana Stores", "Bihar", "Patna", "ABCPS1234K", 0, None, 0),
    ("Test Patna Wholesale Mart", "Bihar", "Patna", "AAKFP5678L", 200000, None, 15000),
    ("Test Muzaffarpur Traders", "Bihar", "Muzaffarpur", None, 25000, None, 0),
    ("Test Gupta General Store", "Bihar", "Gaya", None, 0, CUSTOMER_GROUP, 3200),
    ("Test Lucknow Fresh Foods", "Uttar Pradesh", "Lucknow", "AAGCL4321M", 0, None, 0),
    ("Test Kolkata Daily Needs", "West Bengal", "Kolkata", "AABFK8765N", 100000, None, 0),
    ("Test Ranchi Retail Point", "Jharkhand", "Ranchi", None, 0, CUSTOMER_GROUP, 0),
    ("Test Bengaluru Super Bazaar", "Karnataka", "Bengaluru", "AAHCB2468P", 0, None, 0),
]

# Vouchers. Lines: (item, qty, unit, batch). Unit is the item's base or pack unit.
ORDERS = [
    ("OBT-SO-1", 6, "Test Sharma Kirana Stores", [("Test Marie Biscuit 200g", 2, "Box", None), ("Test Basmati Rice 5kg", 3, "Bag", None)]),
    ("OBT-SO-2", 5, "Test Lucknow Fresh Foods", [("Test Pure Ghee 1L", 1, "Case", None), ("Test Mango Drink 1L", 2, "Case", None)]),
    ("OBT-SO-3", 2, "Test Gupta General Store", [("Test Bath Soap 100g", 1, "Box", None)]),
]
INVOICES = [
    ("OBT-INV-1", 4, "Test Patna Wholesale Mart", [("Test Marie Biscuit 200g", 5, "Box", "MB-2611"), ("Test Wheat Atta 10kg", 10, "Bag", "ATTA-2611"),
                                                   ("Test Fresh Milk 500ml", 24, "Pcs", "MILK-2612")]),
    ("OBT-INV-2", 3, "Test Kolkata Daily Needs", [("Test Packaged Water 1L", 2, "Case", "PW-2612"), ("Test Toothpaste 150g", 2, "Box", None)]),
    ("OBT-INV-3", 3, "Test Muzaffarpur Traders", [("Test Cream Biscuit 100g", 2, "Box", "CB-2611"), ("Test Bath Soap 100g", 1, "Box", None)]),
    ("OBT-INV-4", 1, "Test Bengaluru Super Bazaar", [("Test Pure Ghee 1L", 6, "Pcs", "GH-2610")]),
]
# number, days ago, customer, invoice, amount (None = the whole invoice), ledger
RECEIPTS = [
    ("OBT-RCPT-1", 2, "Test Patna Wholesale Mart", "OBT-INV-1", None, "Cash"),
    ("OBT-RCPT-2", 1, "Test Kolkata Daily Needs", "OBT-INV-2", 500, "HDFC Bank"),
]
CREDIT_NOTES = [
    ("OBT-CN-1", 1, "Test Muzaffarpur Traders", "OBT-INV-3", [("Test Cream Biscuit 100g", 1, "Box", "CB-2611")]),
]

INVOICE_TYPE, CREDIT_TYPE = "OrderBeat Invoice", "OrderBeat Credit Note"

# ---------------------------------------------------------------- helpers

def esc(s):
    return html.escape(str(s).strip(), quote=True)


def num(x):
    return f"{x:.2f}"


def tdate(d):
    return d.strftime("%Y%m%d")


def jd(d):
    """Tally's day number: days since 31 Dec 1899, with its printed form."""
    return f'JD="{(d - dt.date(1899, 12, 31)).days}" P="{d.strftime("%d-%b-%Y")}"'


def gstin(state, pan):
    """A GSTIN with a correct check character, so Tally accepts it."""
    chars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
    base = f"{STATE_CODES[state]}{pan}1Z"
    total = 0
    for i, c in enumerate(base):
        v = chars.index(c) * (2 if i % 2 else 1)
        total += v // 36 + v % 36
    return base + chars[(36 - total % 36) % 36]


class Tally:
    def __init__(self, url, company, dry_run=False, update=False):
        self.url, self.company, self.dry_run, self.update = url, company, dry_run, update
        self.failed = 0

    def post(self, body):
        req = urllib.request.Request(self.url, data=body.encode("utf-8"), headers={"Content-Type": "text/xml"})
        with urllib.request.urlopen(req, timeout=120) as r:
            return r.read().decode("utf-8", "replace")

    def send(self, what, report, inner):
        xml = f"""<ENVELOPE>
  <HEADER><TALLYREQUEST>Import Data</TALLYREQUEST></HEADER>
  <BODY><IMPORTDATA>
    <REQUESTDESC><REPORTNAME>{report}</REPORTNAME><STATICVARIABLES><SVCURRENTCOMPANY>{esc(self.company)}</SVCURRENTCOMPANY></STATICVARIABLES></REQUESTDESC>
    <REQUESTDATA><TALLYMESSAGE xmlns:UDF="TallyUDF">{inner}
    </TALLYMESSAGE></REQUESTDATA>
  </IMPORTDATA></BODY>
</ENVELOPE>"""
        if self.dry_run:
            print(xml)
            return ""
        res = self.post(xml)
        count = lambda tag: int((re.search(f"<{tag}>(\\d+)</{tag}>", res) or [0, "0"])[1])
        errors = re.findall(r"<LINEERROR>(.*?)</LINEERROR>", res, re.S)
        if any("already exists" in e.lower() or "duplicate" in e.lower() for e in errors):
            if self.update and 'ACTION="Create"' in inner and report == "All Masters":
                return self.send(what + " (updated)", report, inner.replace('ACTION="Create"', 'ACTION="Alter"', 1))
            print(f"  = {what} (already there)")
        elif count("CREATED") + count("ALTERED") > 0 and not count("ERRORS") and not count("EXCEPTIONS"):
            print(f"  + {what}")
            return res
        else:
            self.failed += 1
            print(f"  ! {what}: {'; '.join(errors) or 'refused'} {res.strip()[:300] if not errors else ''}")
        return ""

    def saved_number(self, res):
        """The number Tally gave the voucher just saved (by the id in its answer)."""
        m = re.search(r"<LASTVCHID>(\d+)</LASTVCHID>", res or "")
        if not m or m[1] == "0":
            return ""
        xml = f"""<ENVELOPE><HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>OBTestSaved</ID></HEADER>
  <BODY><DESC><STATICVARIABLES><SVCURRENTCOMPANY>{esc(self.company)}</SVCURRENTCOMPANY><SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT></STATICVARIABLES>
  <TDL><TDLMESSAGE><COLLECTION NAME="OBTestSaved"><TYPE>Voucher</TYPE><FETCH>VOUCHERNUMBER</FETCH><FILTER>OBTestSavedF</FILTER></COLLECTION>
  <SYSTEM TYPE="Formula" NAME="OBTestSavedF">$MasterID = {m[1]}</SYSTEM></TDLMESSAGE></TDL></DESC></BODY></ENVELOPE>"""
        n = re.search(r"<VOUCHERNUMBER[^>]*>([^<]*)</VOUCHERNUMBER>", self.post(xml))
        return html.unescape(n[1]).strip() if n else ""

    def master(self, what, inner):
        self.send(what, "All Masters", inner)

    def voucher(self, what, build, number):
        """Sends a voucher; when Tally numbers it itself, sends it again under that
        number, so its bill and order references match, as if made in Tally."""
        res = self.send(what, "Vouchers", build(number))
        given = self.saved_number(res)
        if given and given != number:
            self.send(f"{what} -> no. {given} in Tally", "Vouchers", build(given))
            return given
        return number


# ---------------------------------------------------------------- masters

def masters(t, books_from):
    since = tdate(books_from)
    print("Units")
    for u in UNITS:
        t.master(u, f'<UNIT NAME="{esc(u)}" ACTION="Create"><NAME>{esc(u)}</NAME><ISSIMPLEUNIT>Yes</ISSIMPLEUNIT><DECIMALPLACES>0</DECIMALPLACES></UNIT>')

    print("Groups")
    for g in STOCK_GROUPS:
        t.master(g, f'<STOCKGROUP NAME="{esc(g)}" ACTION="Create"><NAME.LIST TYPE="String"><NAME>{esc(g)}</NAME></NAME.LIST><PARENT/></STOCKGROUP>')
    t.master(CUSTOMER_GROUP, f'<GROUP NAME="{esc(CUSTOMER_GROUP)}" ACTION="Create"><NAME.LIST TYPE="String"><NAME>{esc(CUSTOMER_GROUP)}</NAME></NAME.LIST>'
                             f'<PARENT>Sundry Debtors</PARENT><ISBILLWISEON>Yes</ISBILLWISEON></GROUP>')

    print("Sales, tax and bank ledgers")

    def ledger(name, parent, extra=""):
        t.master(name, f'<LEDGER NAME="{esc(name)}" ACTION="Create"><NAME.LIST TYPE="String"><NAME>{esc(name)}</NAME></NAME.LIST>'
                       f'<PARENT>{esc(parent)}</PARENT>{extra}</LEDGER>')

    for r in (5, 12, 18):
        ledger(f"Sales @{r}%", "Sales Accounts", "<ISINVENTORYAFFECTED>Yes</ISINVENTORYAFFECTED>")
    ledger("Sales Exempt", "Sales Accounts", "<ISINVENTORYAFFECTED>Yes</ISINVENTORYAFFECTED>")
    for r in (5, 12, 18):
        half = f"{r / 2:g}"
        for head, own, name in (("CGST", half, f"Output CGST {half}%"), ("SGST/UTGST", half, f"Output SGST {half}%"), ("IGST", f"{r}", f"Output IGST {r}%")):
            ledger(name, "Duties & Taxes", f"<TAXTYPE>GST</TAXTYPE><GSTDUTYHEAD>{esc(head)}</GSTDUTYHEAD><RATEOFTAXCALCULATION>{own}</RATEOFTAXCALCULATION>")
    ledger("HDFC Bank", "Bank Accounts")
    ledger("Round Off", "Indirect Expenses")

    print("Customers")
    for name, state, city, pan, limit, group, opening in CUSTOMERS:
        reg = "Regular" if pan else "Unregistered/Consumer"
        gst = gstin(state, pan) if pan else ""
        parts = [f'<LEDGER NAME="{esc(name)}" ACTION="Create"><NAME.LIST TYPE="String"><NAME>{esc(name)}</NAME></NAME.LIST>',
                 f"<PARENT>{esc(group or 'Sundry Debtors')}</PARENT><ISBILLWISEON>Yes</ISBILLWISEON>",
                 f"<LEDSTATENAME>{esc(state)}</LEDSTATENAME><COUNTRYNAME>India</COUNTRYNAME>",
                 f"<GSTREGISTRATIONTYPE>{reg}</GSTREGISTRATIONTYPE>" + (f"<PARTYGSTIN>{gst}</PARTYGSTIN>" if gst else ""),
                 f"<LEDGERMOBILE>98{zlib.crc32(name.encode()) % 10**8:08d}</LEDGERMOBILE>",
                 f"<LEDMAILINGDETAILS.LIST><APPLICABLEFROM>{since}</APPLICABLEFROM><MAILINGNAME>{esc(name)}</MAILINGNAME>"
                 f"<ADDRESS.LIST><ADDRESS>Main Road</ADDRESS><ADDRESS>{esc(city)}</ADDRESS></ADDRESS.LIST>"
                 f"<STATE>{esc(state)}</STATE><COUNTRY>India</COUNTRY></LEDMAILINGDETAILS.LIST>",
                 f"<LEDGSTREGDETAILS.LIST><APPLICABLEFROM>{since}</APPLICABLEFROM><GSTREGISTRATIONTYPE>{reg}</GSTREGISTRATIONTYPE>"
                 f"<PLACEOFSUPPLY>{esc(state)}</PLACEOFSUPPLY>" + (f"<GSTIN>{gst}</GSTIN>" if gst else "") + "</LEDGSTREGDETAILS.LIST>"]
        if limit:
            parts.append(f"<CREDITLIMIT>-{num(limit)}</CREDITLIMIT>")
        if opening:
            bill_day = tdate(books_from - dt.timedelta(days=1))
            parts.append(f"<OPENINGBALANCE>-{num(opening)}</OPENINGBALANCE>"
                         f"<BILLALLOCATIONS.LIST><NAME>OPEN-{esc(name.split()[1].upper())}</NAME><BILLDATE>{bill_day}</BILLDATE>"
                         f"<OPENINGBALANCE>-{num(opening)}</OPENINGBALANCE><ISADVANCE>No</ISADVANCE></BILLALLOCATIONS.LIST>")
        parts.append("</LEDGER>")
        t.master(name, "".join(parts))

    print("Items")
    soon = dt.date.today() + dt.timedelta(days=7)
    for name, rate, hsn, group, base, pack, price, stock in ITEMS:
        by_batch = isinstance(stock, list)
        p = [f'<STOCKITEM NAME="{esc(name)}" ACTION="Create"><NAME.LIST TYPE="String"><NAME>{esc(name)}</NAME></NAME.LIST>',
             f"<PARENT>{esc(group)}</PARENT><BASEUNITS>{esc(base)}</BASEUNITS>"]
        if pack:
            # Tally: "Where DENOMINATOR <base> = CONVERSION <pack>": 12 Pcs = 1 Box.
            p.append(f"<ADDITIONALUNITS>{esc(pack[0])}</ADDITIONALUNITS><DENOMINATOR>{pack[1]}</DENOMINATOR><CONVERSION>1</CONVERSION>")
        p.append(f"<ISBATCHWISEON>{'Yes' if by_batch and stock else 'No'}</ISBATCHWISEON><ISPERISHABLEON>{'Yes' if by_batch and stock else 'No'}</ISPERISHABLEON>")
        half = rate / 2
        p.append(f"""<GSTAPPLICABLE>&#4; Applicable</GSTAPPLICABLE><GSTTYPEOFSUPPLY>Goods</GSTTYPEOFSUPPLY>
            <GSTDETAILS.LIST><APPLICABLEFROM>{since}</APPLICABLEFROM><HSNCODE>{hsn}</HSNCODE>
              <TAXABILITY>{'Taxable' if rate else 'Exempt'}</TAXABILITY><SRCOFGSTDETAILS>Specify Details Here</SRCOFGSTDETAILS>
              <STATEWISEDETAILS.LIST><STATENAME>&#4; Any</STATENAME>
                <RATEDETAILS.LIST><GSTRATEDUTYHEAD>CGST</GSTRATEDUTYHEAD><GSTRATEVALUATIONTYPE>Based on Value</GSTRATEVALUATIONTYPE><GSTRATE>{half:g}</GSTRATE></RATEDETAILS.LIST>
                <RATEDETAILS.LIST><GSTRATEDUTYHEAD>SGST/UTGST</GSTRATEDUTYHEAD><GSTRATEVALUATIONTYPE>Based on Value</GSTRATEVALUATIONTYPE><GSTRATE>{half:g}</GSTRATE></RATEDETAILS.LIST>
                <RATEDETAILS.LIST><GSTRATEDUTYHEAD>IGST</GSTRATEDUTYHEAD><GSTRATEVALUATIONTYPE>Based on Value</GSTRATEVALUATIONTYPE><GSTRATE>{rate:g}</GSTRATE></RATEDETAILS.LIST>
              </STATEWISEDETAILS.LIST></GSTDETAILS.LIST>
            <HSNDETAILS.LIST><APPLICABLEFROM>{since}</APPLICABLEFROM><HSNCODE>{hsn}</HSNCODE><SRCOFHSNDETAILS>Specify Details Here</SRCOFHSNDETAILS></HSNDETAILS.LIST>
            <STANDARDPRICELIST.LIST><DATE>{since}</DATE><RATE>{num(price)}/{esc(base)}</RATE></STANDARDPRICELIST.LIST>""")
        cost = round(price * 0.8, 2)  # opening stock valued at 80% of the price
        lots = []
        if by_batch:
            for batch, expiry, qty in stock:
                exp = soon if expiry == "SOON" else dt.date.fromisoformat(expiry)
                lots.append((batch, exp, qty))
        elif stock:
            lots.append(("Primary Batch", None, stock))
        total = sum(q for _, _, q in lots)
        # Tally keeps the pack figure with the quantity ("24 Pcs = 2 Box"); give it.
        qty = lambda q: f"{q} {esc(base)}" + (f" = {round(q / pack[1], 2):g} {esc(pack[0])}" if pack else "")
        if total:
            p.append(f"<OPENINGBALANCE>{qty(total)}</OPENINGBALANCE><OPENINGVALUE>-{num(total * cost)}</OPENINGVALUE>"
                     f"<OPENINGRATE>{num(cost)}/{esc(base)}</OPENINGRATE>")
            for batch, exp, n in lots:
                p.append(f"<BATCHALLOCATIONS.LIST><GODOWNNAME>Main Location</GODOWNNAME><BATCHNAME>{esc(batch)}</BATCHNAME>"
                         + (f"<EXPIRYPERIOD {jd(exp)}>{exp.strftime('%d-%b-%Y')}</EXPIRYPERIOD>" if exp else "")
                         + f"<OPENINGBALANCE>{qty(n)}</OPENINGBALANCE><OPENINGVALUE>-{num(n * cost)}</OPENINGVALUE>"
                           f"<OPENINGRATE>{num(cost)}/{esc(base)}</OPENINGRATE></BATCHALLOCATIONS.LIST>")
        p.append("</STOCKITEM>")
        t.master(name, "".join(p))

    print("Voucher types for OrderBeat")
    for name, parent in ((INVOICE_TYPE, "Sales"), (CREDIT_TYPE, "Credit Note")):
        t.master(name, f'<VOUCHERTYPE NAME="{esc(name)}" ACTION="Create"><NAME.LIST TYPE="String"><NAME>{esc(name)}</NAME></NAME.LIST>'
                       f"<PARENT>{parent}</PARENT><NUMBERINGMETHOD>Manual</NUMBERINGMETHOD><PREVENTDUPLICATES>Yes</PREVENTDUPLICATES>"
                       f"<ISACTIVE>Yes</ISACTIVE><AFFECTSSTOCK>Yes</AFFECTSSTOCK></VOUCHERTYPE>")


# ---------------------------------------------------------------- vouchers

ITEM = {i[0]: i for i in ITEMS}
PARTY = {c[0]: c for c in CUSTOMERS}


def line_amounts(item, qty, unit, party):
    name, rate, _, _, base, pack, price, _ = ITEM[item]
    per = price * (pack[1] if pack and unit == pack[0] else 1)
    taxable = round(qty * per, 2)
    home = PARTY[party][1] == HOME_STATE
    half = round(taxable * rate / 200, 2)
    tax = {"cgst": half if home else 0, "sgst": half if home else 0, "igst": 0 if home else round(taxable * rate / 100, 2)}
    return per, taxable, rate, tax


def sales_voucher(kind, vid, number, day, party, lines, against=None):
    """kind: ORDER, INVOICE or CREDIT, laid out as the OrderBeat connector sends them."""
    vtype = {"ORDER": "Sales Order", "INVOICE": "Sales", "CREDIT": "Credit Note"}[kind]
    sign, goods_in = (-1, "Yes") if kind == "CREDIT" else (1, "No")
    state = PARTY[party][1]
    out = [f'<VOUCHER REMOTEID="obtestdata-{esc(vid)}" VCHTYPE="{vtype}" ACTION="Create" OBJVIEW="Invoice Voucher View">',
           f"<DATE>{tdate(day)}</DATE><VOUCHERTYPENAME>{vtype}</VOUCHERTYPENAME><VOUCHERNUMBER>{esc(number)}</VOUCHERNUMBER>",
           f"<PARTYLEDGERNAME>{esc(party)}</PARTYLEDGERNAME><PARTYNAME>{esc(party)}</PARTYNAME>",
           "<PERSISTEDVIEW>Invoice Voucher View</PERSISTEDVIEW><ISINVOICE>Yes</ISINVOICE>",
           f"<STATENAME>{esc(state)}</STATENAME><PLACEOFSUPPLY>{esc(state)}</PLACEOFSUPPLY><COUNTRYOFRESIDENCE>India</COUNTRYOFRESIDENCE>",
           f"<NARRATION>OrderBeat test data, safe to delete</NARRATION>"]
    if kind == "ORDER":
        out.append(f"<REFERENCE>{esc(number)}</REFERENCE>")
    if kind == "CREDIT":
        out.append(f"<REFERENCE>{esc(against)}</REFERENCE>")
    taxes, total = {}, 0.0
    for item, qty, unit, batch in lines:
        per, taxable, rate, tax = line_amounts(item, qty, unit, party)
        sales = f"Sales @{rate}%" if rate else "Sales Exempt"
        alloc = f"<GODOWNNAME>Main Location</GODOWNNAME><BATCHNAME>{esc(batch or 'Primary Batch')}</BATCHNAME>"
        if kind == "ORDER":
            alloc += f"<ORDERNO>{esc(number)}</ORDERNO><ORDERDUEDATE {jd(day)}>{day.strftime('%d-%b-%Y')}</ORDERDUEDATE>"
        out.append(f"""<ALLINVENTORYENTRIES.LIST>
              <STOCKITEMNAME>{esc(item)}</STOCKITEMNAME><ISDEEMEDPOSITIVE>{goods_in}</ISDEEMEDPOSITIVE>
              <RATE>{num(per)}/{esc(unit)}</RATE><ACTUALQTY>{qty} {esc(unit)}</ACTUALQTY><BILLEDQTY>{qty} {esc(unit)}</BILLEDQTY><AMOUNT>{num(sign * taxable)}</AMOUNT>
              <BATCHALLOCATIONS.LIST>{alloc}<AMOUNT>{num(sign * taxable)}</AMOUNT><ACTUALQTY>{qty} {esc(unit)}</ACTUALQTY><BILLEDQTY>{qty} {esc(unit)}</BILLEDQTY></BATCHALLOCATIONS.LIST>
              <ACCOUNTINGALLOCATIONS.LIST><LEDGERNAME>{esc(sales)}</LEDGERNAME><ISDEEMEDPOSITIVE>{goods_in}</ISDEEMEDPOSITIVE><AMOUNT>{num(sign * taxable)}</AMOUNT></ACCOUNTINGALLOCATIONS.LIST>
            </ALLINVENTORYENTRIES.LIST>""")
        total += taxable
        for head, amt in tax.items():
            if amt:
                own = f"{rate / 2:g}" if head != "igst" else f"{rate}"
                led = f"Output {head.upper()} {own}%"
                taxes[led] = round(taxes.get(led, 0) + amt, 2)
                total += amt
    total = round(total, 2)
    bill = ""
    if kind == "INVOICE":
        bill = f"<BILLALLOCATIONS.LIST><NAME>{esc(number)}</NAME><BILLTYPE>New Ref</BILLTYPE><AMOUNT>{num(-total)}</AMOUNT></BILLALLOCATIONS.LIST>"
    elif kind == "CREDIT":
        bill = f"<BILLALLOCATIONS.LIST><NAME>{esc(against)}</NAME><BILLTYPE>Agst Ref</BILLTYPE><AMOUNT>{num(total)}</AMOUNT></BILLALLOCATIONS.LIST>"
    party_in = "No" if kind == "CREDIT" else "Yes"
    out.append(f"<LEDGERENTRIES.LIST><LEDGERNAME>{esc(party)}</LEDGERNAME><ISDEEMEDPOSITIVE>{party_in}</ISDEEMEDPOSITIVE><ISPARTYLEDGER>Yes</ISPARTYLEDGER>"
               f"<AMOUNT>{num(-sign * total)}</AMOUNT>{bill}</LEDGERENTRIES.LIST>")
    for led, amt in taxes.items():
        out.append(f"<LEDGERENTRIES.LIST><LEDGERNAME>{esc(led)}</LEDGERNAME><ISDEEMEDPOSITIVE>{goods_in}</ISDEEMEDPOSITIVE><AMOUNT>{num(sign * amt)}</AMOUNT></LEDGERENTRIES.LIST>")
    out.append("</VOUCHER>")
    return "\n".join(out), total


def receipt_voucher(vid, number, day, party, against, amount, ledger):
    return f"""<VOUCHER REMOTEID="obtestdata-{esc(vid)}" VCHTYPE="Receipt" ACTION="Create">
            <DATE>{tdate(day)}</DATE><VOUCHERTYPENAME>Receipt</VOUCHERTYPENAME><VOUCHERNUMBER>{esc(number)}</VOUCHERNUMBER>
            <PARTYLEDGERNAME>{esc(party)}</PARTYLEDGERNAME><NARRATION>OrderBeat test data, safe to delete</NARRATION>
            <ALLLEDGERENTRIES.LIST><LEDGERNAME>{esc(party)}</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>{num(amount)}</AMOUNT>
              <BILLALLOCATIONS.LIST><NAME>{esc(against)}</NAME><BILLTYPE>Agst Ref</BILLTYPE><AMOUNT>{num(amount)}</AMOUNT></BILLALLOCATIONS.LIST>
            </ALLLEDGERENTRIES.LIST>
            <ALLLEDGERENTRIES.LIST><LEDGERNAME>{esc(ledger)}</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>{num(-amount)}</AMOUNT></ALLLEDGERENTRIES.LIST>
          </VOUCHER>"""


def vouchers(t, today):
    ago = lambda n: today - dt.timedelta(days=n)
    print("Sales orders")
    for vid, days, party, lines in ORDERS:
        total = sales_voucher("ORDER", vid, vid, ago(days), party, lines)[1]
        t.voucher(f"{vid} {party} {num(total)}", lambda n, v=vid, d=days, p=party, l=lines: sales_voucher("ORDER", v, n, ago(d), p, l)[0], vid)
    print("Sales invoices")
    totals, bills = {}, {}
    for vid, days, party, lines in INVOICES:
        totals[vid] = sales_voucher("INVOICE", vid, vid, ago(days), party, lines)[1]
        bills[vid] = t.voucher(f"{vid} {party} {num(totals[vid])}",
                               lambda n, v=vid, d=days, p=party, l=lines: sales_voucher("INVOICE", v, n, ago(d), p, l)[0], vid)
    print("Receipts")
    for vid, days, party, against, amount, ledger in RECEIPTS:
        amount = amount or totals[against]
        bill = bills.get(against, against)
        t.voucher(f"{vid} {party} {num(amount)} against bill {bill}",
                  lambda n, v=vid, d=days, p=party, b=bill, a=amount, lg=ledger: receipt_voucher(v, n, ago(d), p, b, a, lg), vid)
    print("Credit notes")
    for vid, days, party, against, lines in CREDIT_NOTES:
        bill = bills.get(against, against)
        total = sales_voucher("CREDIT", vid, vid, ago(days), party, lines, bill)[1]
        t.voucher(f"{vid} {party} {num(total)} against bill {bill}",
                  lambda n, v=vid, d=days, p=party, l=lines, b=bill: sales_voucher("CREDIT", v, n, ago(d), p, l, b)[0], vid)


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--tally", default="http://127.0.0.1:9000", help="Tally's address and port")
    ap.add_argument("--company", required=True, help="the test company, exactly as named in Tally")
    ap.add_argument("--books-from", default="2026-04-01", help="the company's books-from date (default 2026-04-01)")
    ap.add_argument("--today", help="date to count voucher dates back from (default today)")
    ap.add_argument("--only", choices=["masters", "vouchers"], help="send only one part")
    ap.add_argument("--dry-run", action="store_true", help="print the XML instead of sending it")
    ap.add_argument("--update", action="store_true", help="also update masters that already exist (units cannot change once an item has vouchers)")
    a = ap.parse_args()
    if any(w in a.company.lower() for w in ("bhavya",)) or "test" not in a.company.lower():
        sys.exit(f"Refusing: '{a.company}' does not look like a test company (its name must contain 'test').")
    t = Tally(a.tally, a.company, a.dry_run, a.update)
    try:
        if a.only != "vouchers":
            masters(t, dt.date.fromisoformat(a.books_from))
        if a.only != "masters":
            vouchers(t, dt.date.fromisoformat(a.today) if a.today else dt.date.today())
    except urllib.error.URLError as e:
        sys.exit(f"Could not reach Tally at {a.tally}: {e.reason}. Is Tally open, with its port on (F1 > Settings > Connectivity)?")
    if t.failed:
        sys.exit(f"\n{t.failed} refused by Tally; see the lines marked !")
    print("\nDone.")


if __name__ == "__main__":
    main()
