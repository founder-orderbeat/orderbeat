// A voucher's e-invoice. Server: backend/internal/httpapi/einvoice.go
export interface Einvoice {
  irn: string;
  status: string;
  ack_no: string;
  ack_date: string;
  /** From the provider's test system: worth nothing. */
  test: boolean;
  ewb_no: string;
  ewb_date: string;
  ewb_valid_till: string;
  can_cancel: boolean;
  /** The signed code to print: a square of qr_size modules, packed into bits. */
  qr_size?: number;
  qr_bits?: string;
}

export interface EinvoiceSettings {
  mode: "OFF" | "TEST" | "LIVE";
  has_token: boolean;
  provider: string;
  company_name: string;
  gstin: string;
  seller_address: string;
  seller_place: string;
  seller_pincode: string;
}

/** The dark modules of the code as one SVG path. */
export function qrPath(size: number, bits: string): string {
  const raw = atob(bits);
  let d = "";
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; ) {
      const dark = (i: number) => (raw.charCodeAt((y * size + i) >> 3) >> (7 - ((y * size + i) & 7))) & 1;
      let n = 0;
      while (x + n < size && dark(x + n)) n++;
      if (n) d += `M${x} ${y}h${n}v1h-${n}z`;
      x += n || 1;
    }
  }
  return d;
}
