// Readable text on a company's chosen brand colour: white on dark colours,
// navy on light ones, picked by WCAG contrast.

const NAVY = "#0f2744";
const WHITE = "#ffffff";

function luminance(hex: string): number | null {
  const m = /^#?([0-9a-f]{6})$/i.exec(hex.trim());
  if (!m) return null;
  const n = parseInt(m[1], 16);
  const ch = [(n >> 16) & 255, (n >> 8) & 255, n & 255].map((v) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
  });
  return 0.2126 * ch[0] + 0.7152 * ch[1] + 0.0722 * ch[2];
}

function contrast(a: number, b: number): number {
  return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
}

/** Text colour for use on `bg`; white when `bg` is not a #rrggbb colour. */
export function readableOn(bg?: string | null): string {
  const l = bg ? luminance(bg) : null;
  if (l === null) return WHITE;
  return contrast(l, luminance(WHITE)!) >= contrast(l, luminance(NAVY)!) ? WHITE : NAVY;
}

/** Style for an element filled with the company colour, or undefined to keep the default. */
export function brandFill(bg?: string | null): { backgroundColor: string; color: string } | undefined {
  if (!bg || luminance(bg) === null) return undefined;
  return { backgroundColor: bg, color: readableOn(bg) };
}
