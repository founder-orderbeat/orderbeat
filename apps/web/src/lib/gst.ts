// GST helpers shared by the customer, item and payment forms. The server runs
// the same checks (backend/internal/httpapi/fields.go); these give the answer
// next to the field before anything is sent.

/** GST state codes (first two digits of a GSTIN). */
export const GST_STATES: [string, string][] = [
  ["01", "Jammu & Kashmir"], ["02", "Himachal Pradesh"], ["03", "Punjab"], ["04", "Chandigarh"],
  ["05", "Uttarakhand"], ["06", "Haryana"], ["07", "Delhi"], ["08", "Rajasthan"], ["09", "Uttar Pradesh"],
  ["10", "Bihar"], ["11", "Sikkim"], ["12", "Arunachal Pradesh"], ["13", "Nagaland"], ["14", "Manipur"],
  ["15", "Mizoram"], ["16", "Tripura"], ["17", "Meghalaya"], ["18", "Assam"], ["19", "West Bengal"],
  ["20", "Jharkhand"], ["21", "Odisha"], ["22", "Chhattisgarh"], ["23", "Madhya Pradesh"], ["24", "Gujarat"],
  ["26", "Dadra & Nagar Haveli and Daman & Diu"], ["27", "Maharashtra"], ["29", "Karnataka"], ["30", "Goa"],
  ["31", "Lakshadweep"], ["32", "Kerala"], ["33", "Tamil Nadu"], ["34", "Puducherry"],
  ["35", "Andaman & Nicobar Islands"], ["36", "Telangana"], ["37", "Andhra Pradesh"], ["38", "Ladakh"],
];

export const stateName = (code?: string) => GST_STATES.find(([c]) => c === code)?.[1] || code || "";

/** The GST slabs offered first; any rate from 0 to 40 is accepted. */
export const GST_RATES = [0, 5, 12, 18, 28, 40];

export const REG_TYPES: [string, string][] = [
  ["REGULAR", "Regular"],
  ["COMPOSITION", "Composition"],
  ["UNREGISTERED", "Unregistered / consumer"],
];

const reGSTIN = /^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$/;

/** Each check returns an error message, or "" when the value is fine. Empty is fine: the fields are optional. */
export const check = {
  pincode: (v: string) => (!v || /^[1-9][0-9]{5}$/.test(v) ? "" : "PIN code is 6 digits"),
  pan: (v: string) => (!v || /^[A-Z]{5}[0-9]{4}[A-Z]$/.test(v) ? "" : "PAN looks like ABCDE1234F"),
  email: (v: string) => (!v || /^[^\s@]+@[^\s@]+\.[^\s@]{2,}$/.test(v) ? "" : "Enter an email like name@shop.com"),
  phone: (v: string) => (!v || /^[0-9+\-\s]{10,15}$/.test(v) ? "" : "Enter a 10-digit mobile number"),
  hsn: (v: string) => (!v || /^([0-9]{4}|[0-9]{6}|[0-9]{8})$/.test(v) ? "" : "HSN is 4, 6 or 8 digits"),
  barcode: (v: string) => (!v || /^[0-9]{8,14}$/.test(v) ? "" : "Barcode is 8 to 14 digits"),
  gstRate: (v: string) => (v === "" || (Number(v) >= 0 && Number(v) <= 40) ? "" : "GST rate is 0 to 40%"),
  gstin: (v: string, stateCode?: string) => {
    if (!v) return "";
    if (!reGSTIN.test(v)) return "GSTIN is 15 characters, like 29ABCDE1234F1Z5";
    if (stateCode && v.slice(0, 2) !== stateCode) return `This GSTIN is for ${stateName(v.slice(0, 2))}, not ${stateName(stateCode)}`;
    return "";
  },
};

/** Tidy typed codes: upper case, no spaces. */
export const code = (v: string) => v.toUpperCase().replace(/\s+/g, "");
export const digits = (v: string) => v.replace(/[^0-9]/g, "");
