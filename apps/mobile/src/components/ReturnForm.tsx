import React, { useState } from "react";
import { View, Text, TextInput, TouchableOpacity, StyleSheet } from "react-native";
import { Lang, t } from "../lib/i18n";
import { CachedItem } from "../lib/masterCache";
import { rank } from "../lib/search";
import { unitInfoOf } from "../lib/units";

const REASONS = ["DAMAGED", "EXPIRED", "UNSOLD", "WRONG_ITEM", "OTHER"] as const;
export type ReturnReason = (typeof REASONS)[number];

/** Goods a shop gives back. Lowers its usual order and shows in the brief. */
export function ReturnForm({
  items,
  lang,
  onSubmit,
}: {
  items: CachedItem[];
  lang: Lang;
  onSubmit: (r: { sku: string; quantities: { unit: string; qty: number }[]; reason: ReturnReason }) => void;
}) {
  const [q, setQ] = useState("");
  const [item, setItem] = useState<CachedItem | null>(null);
  const [unit, setUnit] = useState("");
  const [qty, setQty] = useState("1");
  const [reason, setReason] = useState<ReturnReason>("DAMAGED");
  const info = item ? unitInfoOf(item) : null;
  const matches = item ? [] : rank(q, items, (i) => [i.name, i.sku]).slice(0, 5);
  return (
    <View style={styles.box}>
      <Text style={styles.title}>{t(lang, "recordReturn")}</Text>
      {item ? (
        <TouchableOpacity onPress={() => setItem(null)}>
          <Text style={styles.picked}>{item.name} ✕</Text>
        </TouchableOpacity>
      ) : (
        <>
          <TextInput style={styles.input} value={q} onChangeText={setQ} placeholder={t(lang, "searchItems")} />
          {q.trim() !== "" &&
            matches.map((m) => (
              <TouchableOpacity
                key={m.id}
                onPress={() => {
                  setItem(m);
                  setUnit(unitInfoOf(m).baseUnit);
                }}
              >
                <Text style={styles.option}>{m.name}</Text>
              </TouchableOpacity>
            ))}
        </>
      )}
      {info && (
        <View style={styles.row}>
          <TextInput style={[styles.input, { width: 70 }]} value={qty} onChangeText={setQty} keyboardType="decimal-pad" />
          {info.units.map((u) => (
            <TouchableOpacity key={u.name} style={[styles.chip, unit === u.name && styles.chipOn]} onPress={() => setUnit(u.name)}>
              <Text style={styles.chipTxt}>{u.name}</Text>
            </TouchableOpacity>
          ))}
        </View>
      )}
      <Text style={styles.muted}>{t(lang, "returnReason")}</Text>
      <View style={styles.row}>
        {REASONS.map((r) => (
          <TouchableOpacity key={r} style={[styles.chip, reason === r && styles.chipOn]} onPress={() => setReason(r)}>
            <Text style={styles.chipTxt}>{t(lang, r)}</Text>
          </TouchableOpacity>
        ))}
      </View>
      <TouchableOpacity
        style={[styles.primary, (!item || !(Number(qty) > 0)) && { opacity: 0.5 }]}
        disabled={!item || !(Number(qty) > 0)}
        onPress={() => {
          if (!item) return;
          onSubmit({ sku: item.sku, quantities: [{ unit, qty: Number(qty) }], reason });
          setItem(null);
          setQ("");
          setQty("1");
        }}
      >
        <Text style={styles.primaryTxt}>{t(lang, "save")}</Text>
      </TouchableOpacity>
    </View>
  );
}

const styles = StyleSheet.create({
  box: { gap: 6, backgroundColor: "#f8fafc", padding: 10, borderRadius: 10, borderWidth: 1, borderColor: "#cbd5e1" },
  title: { fontWeight: "800", color: "#0f2744" },
  muted: { fontSize: 11, color: "#64748b" },
  input: { borderWidth: 1, borderColor: "#cbd5e1", borderRadius: 8, paddingHorizontal: 8, paddingVertical: 6, backgroundColor: "#fff" },
  option: { paddingVertical: 6, color: "#0f2744" },
  picked: { fontWeight: "700", color: "#0d6e6e" },
  row: { flexDirection: "row", flexWrap: "wrap", gap: 6, alignItems: "center" },
  chip: { borderWidth: 1, borderColor: "#cbd5e1", borderRadius: 14, paddingHorizontal: 10, paddingVertical: 4 },
  chipOn: { backgroundColor: "#ccfbf1", borderColor: "#0d6e6e" },
  chipTxt: { fontSize: 12 },
  primary: { backgroundColor: "#0f2744", borderRadius: 10, padding: 10, alignItems: "center" },
  primaryTxt: { color: "#fff", fontWeight: "700" },
});
