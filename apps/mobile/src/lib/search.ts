// Typo-tolerant search for short names ("tata tea 500", "parle g"), mirroring
// backend/internal/search so offline results match the server's.

export function normalize(s: string): string[] {
  let out = "";
  let prev = "";
  for (const ch of s.toLowerCase()) {
    const isAlnum = /[\p{L}\p{N}]/u.test(ch);
    if (isAlnum) {
      const isDigit = /\p{N}/u.test(ch);
      const prevAlnum = prev !== "" && /[\p{L}\p{N}]/u.test(prev);
      if (prevAlnum && isDigit !== /\p{N}/u.test(prev)) out += " ";
      out += ch;
      prev = ch;
    } else {
      out += " ";
      prev = " ";
    }
  }
  return out.split(/\s+/).filter(Boolean);
}

function distance(a: string, b: string): number {
  const ra = [...a];
  const rb = [...b];
  const n = ra.length;
  const m = rb.length;
  const d: number[][] = Array.from({ length: n + 1 }, (_, i) => {
    const row = new Array(m + 1).fill(0);
    row[0] = i;
    return row;
  });
  for (let j = 0; j <= m; j++) d[0][j] = j;
  for (let i = 1; i <= n; i++) {
    for (let j = 1; j <= m; j++) {
      const cost = ra[i - 1] === rb[j - 1] ? 0 : 1;
      d[i][j] = Math.min(d[i - 1][j] + 1, d[i][j - 1] + 1, d[i - 1][j - 1] + cost);
      if (i > 1 && j > 1 && ra[i - 1] === rb[j - 2] && ra[i - 2] === rb[j - 1]) {
        d[i][j] = Math.min(d[i][j], d[i - 2][j - 2] + 1);
      }
    }
  }
  return d[n][m];
}

const allowedTypos = (t: string) => {
  const n = [...t].length;
  return n >= 7 ? 2 : n >= 4 ? 1 : 0;
};
const isNumber = (s: string) => s !== "" && /^\p{N}+$/u.test(s);

/** Rough phonetic key for Indian spellings: "ashirwad" ~ "aashirvaad". */
export function fold(s: string): string {
  for (const [a, b] of [["aa", "a"], ["ee", "i"], ["oo", "u"], ["ph", "f"], ["w", "v"], ["z", "j"]]) s = s.split(a).join(b);
  let out = "";
  let prev = "";
  for (const ch of s) {
    if (ch === "h" && prev !== "" && !"aeiou".includes(prev)) continue;
    if (ch === prev) continue;
    out += ch;
    prev = ch;
  }
  return out;
}

function tokenScore(q: string, c: string): number {
  if (q === c) return 3;
  if (isNumber(q) || isNumber(c)) return isNumber(q) && isNumber(c) && c.startsWith(q) ? 2 : 0;
  if ([...q].length >= 2 && c.startsWith(q)) return 2;
  const k = allowedTypos(q);
  if (k === 0) {
    const rq = [...q];
    const rcc = [...c];
    return rq.length === 3 && rcc.length === 3 && rq[0] === rcc[0] && distance(q, c) === 1 ? 1.2 : 0;
  }
  if (distance(q, c) <= k) return 1.5;
  if ([...q].length >= 5 && fold(q) === fold(c)) return 1.4;
  const rc = [...c];
  const lq = [...q].length;
  if (rc.length > lq && distance(q, rc.slice(0, lq).join("")) <= k) return 1.2;
  return 0;
}

/** 0 = no match: every query word must match one of the name's words. */
export function score(query: string, ...names: string[]): number {
  const qt = normalize(query);
  if (qt.length === 0) return 0;
  let best = 0;
  for (const name of names) {
    const ct = normalize(name);
    if (ct.length === 0) continue;
    // Words often typed together: "redlabel", "parleg", "surfexcel".
    const n0 = ct.length;
    for (let i = 0; i + 1 < n0 && i < 6; i++) {
      if (!isNumber(ct[i]) && !isNumber(ct[i + 1])) ct.push(ct[i] + ct[i + 1]);
    }
    let total = 0;
    let ok = true;
    for (const q of qt) {
      let tb = 0;
      for (const c of ct) tb = Math.max(tb, tokenScore(q, c));
      if (tb === 0) {
        ok = false;
        break;
      }
      total += tb;
    }
    if (!ok) continue;
    let s = total / qt.length;
    if (tokenScore(qt[0], ct[0]) >= 2) s += 0.5;
    s -= 0.01 * (ct.length - qt.length);
    best = Math.max(best, s);
  }
  return best;
}

/** Docs matching the query, best first. Empty query returns all docs. */
export function rank<T>(query: string, docs: T[], namesOf: (d: T) => string[]): T[] {
  if (!query.trim()) return docs;
  return docs
    .map((d, i) => ({ d, i, s: score(query, ...namesOf(d)) }))
    .filter((x) => x.s > 0)
    .sort((a, b) => b.s - a.s || a.i - b.i)
    .map((x) => x.d);
}
