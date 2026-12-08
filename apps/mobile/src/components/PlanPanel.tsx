import React, { useState } from "react";
import { View, Text, TouchableOpacity, StyleSheet } from "react-native";
import { fmtINR } from "../lib/api";
import { has, Lang, t } from "../lib/i18n";
import { PartyPlan, PlanLine, RepPlan } from "../lib/plan";

/** The rep's day: shops in visit order, each with its brief and suggested cart. */
export function PlanPanel({
  plan,
  lang,
  selectedPartyId,
  onSelect,
  onUseCart,
  onNotRelevant,
}: {
  plan: RepPlan | null | undefined;
  lang: Lang;
  selectedPartyId: string;
  onSelect: (partyId: string) => void;
  onUseCart: (shop: PartyPlan) => void;
  onNotRelevant: (shop: PartyPlan, line: PlanLine) => void;
}) {
  const [open, setOpen] = useState<string>("");
  if (!plan) return null;
  const kpis = plan.kpi_order || [];
  const values = plan.kpis_month_to_date || {};
  return (
    <View style={styles.box}>
      <Text style={styles.title}>
        {t(lang, "todaysPlan")} · {plan.shops.length}
      </Text>
      {!!plan.covering_for?.length && (
        <Text style={styles.muted}>
          {t(lang, "coveringFor")}: {plan.covering_for.join(", ")}
        </Text>
      )}
      {kpis.length > 0 && (
        <View style={styles.kpiRow}>
          <Text style={styles.muted}>{t(lang, "kpiTitle")}:</Text>
          {kpis.map((k) => (
            <Text key={k} style={styles.kpi}>
              {has(k) ? t(lang, k) : k}{" "}
              {k === "ORDER_VALUE" || k === "COLLECTIONS" ? fmtINR(values[k] || 0) : Math.round((values[k] || 0) * 10) / 10}
              {values[`${k}_TARGET`] ? ` / ${k === "ORDER_VALUE" ? fmtINR(values[`${k}_TARGET`]) : values[`${k}_TARGET`]}` : ""}
            </Text>
          ))}
        </View>
      )}
      {plan.shops.length === 0 && <Text style={styles.muted}>{t(lang, "noPlan")}</Text>}
      {plan.shops.map((s) => (
        <ShopCard
          key={s.party_id}
          shop={s}
          lang={lang}
          active={selectedPartyId === s.party_id}
          expanded={open === s.party_id}
          onPress={() => {
            onSelect(s.party_id);
            setOpen(open === s.party_id ? "" : s.party_id);
          }}
          onUseCart={() => onUseCart(s)}
          onNotRelevant={(l) => onNotRelevant(s, l)}
        />
      ))}
      {!!plan.worth_a_visit_off_beat?.length && (
        <>
          <Text style={[styles.title, { marginTop: 8 }]}>{t(lang, "worthAVisit")}</Text>
          {plan.worth_a_visit_off_beat.map((s) => (
            <ShopCard
              key={s.party_id}
              shop={s}
              lang={lang}
              active={selectedPartyId === s.party_id}
              expanded={open === s.party_id}
              onPress={() => {
                onSelect(s.party_id);
                setOpen(open === s.party_id ? "" : s.party_id);
              }}
              onUseCart={() => onUseCart(s)}
              onNotRelevant={(l) => onNotRelevant(s, l)}
            />
          ))}
        </>
      )}
    </View>
  );
}

function ShopCard({
  shop,
  lang,
  active,
  expanded,
  onPress,
  onUseCart,
  onNotRelevant,
}: {
  shop: PartyPlan;
  lang: Lang;
  active: boolean;
  expanded: boolean;
  onPress: () => void;
  onUseCart: () => void;
  onNotRelevant: (l: PlanLine) => void;
}) {
  const due = shop.flags?.includes("REORDER_DUE");
  const label = shop.cart_label === "Popular nearby" ? t(lang, "popularNearby") : t(lang, "usualOrder");
  return (
    <View style={[styles.card, active && styles.cardActive]}>
      <TouchableOpacity onPress={onPress} accessibilityRole="button">
        <View style={styles.row}>
          <Text style={styles.shopName}>
            {shop.sequence ? `${shop.sequence}. ` : ""}
            {shop.name}
          </Text>
          {shop.open_due > 0 && (
            <Text style={styles.due}>
              {t(lang, "due")} {fmtINR(shop.open_due)}
            </Text>
          )}
        </View>
        <Text style={styles.muted}>
          {shop.area}
          {due ? ` · ${t(lang, "reorderDue")}` : ""}
        </Text>
        {/* Brief lines are composed on the server in English today. */}
        {(shop.brief || []).slice(0, expanded ? 10 : 2).map((b) => (
          <Text key={b} style={styles.brief}>
            • {b}
          </Text>
        ))}
      </TouchableOpacity>
      {expanded && (
        <View style={{ gap: 4, marginTop: 6 }}>
          <Text style={styles.sub}>
            {label} ({shop.cart.length})
          </Text>
          {shop.cart.map((l) => (
            <View key={l.item_id} style={styles.lineRow}>
              <View style={{ flex: 1 }}>
                <Text style={[styles.lineName, !l.in_stock && styles.greyed]}>
                  {l.item_name} · {l.qty_text}
                  {!l.in_stock ? ` · ${t(lang, "outOfStock")}` : ""}
                </Text>
                <Text style={styles.reason}>{l.reason}</Text>
              </View>
              <TouchableOpacity style={styles.smallBtn} onPress={() => onNotRelevant(l)} accessibilityLabel={`${t(lang, "notRelevant")}: ${l.item_name}`}>
                <Text style={styles.smallTxt}>{t(lang, "notRelevant")}</Text>
              </TouchableOpacity>
            </View>
          ))}
          {shop.cart.length > 0 && (
            <TouchableOpacity style={styles.primary} onPress={onUseCart}>
              <Text style={styles.primaryTxt}>{t(lang, "useSuggested")}</Text>
            </TouchableOpacity>
          )}
        </View>
      )}
    </View>
  );
}

const styles = StyleSheet.create({
  box: { gap: 6, backgroundColor: "#ffffff", borderRadius: 12, padding: 10, borderWidth: 1, borderColor: "#e2e8f0" },
  title: { fontWeight: "800", color: "#0f2744", fontSize: 15 },
  muted: { fontSize: 11, color: "#64748b" },
  kpiRow: { flexDirection: "row", flexWrap: "wrap", gap: 8, alignItems: "center" },
  kpi: { fontSize: 11, fontWeight: "700", color: "#0d6e6e" },
  card: { borderWidth: 1, borderColor: "#e2e8f0", borderRadius: 10, padding: 8, gap: 2 },
  cardActive: { borderColor: "#0d6e6e", backgroundColor: "#f0fdfa" },
  row: { flexDirection: "row", justifyContent: "space-between", gap: 6 },
  shopName: { fontWeight: "700", color: "#0f2744", flex: 1 },
  due: { fontWeight: "700", color: "#b45309", fontSize: 12 },
  brief: { fontSize: 12, color: "#334155" },
  sub: { fontWeight: "700", color: "#0f2744", fontSize: 12 },
  lineRow: { flexDirection: "row", alignItems: "center", gap: 6 },
  lineName: { fontSize: 13, fontWeight: "600", color: "#0f2744" },
  greyed: { color: "#94a3b8" },
  reason: { fontSize: 11, color: "#64748b" },
  smallBtn: { borderWidth: 1, borderColor: "#cbd5e1", borderRadius: 8, paddingHorizontal: 6, paddingVertical: 4 },
  smallTxt: { fontSize: 10, color: "#475569" },
  primary: { backgroundColor: "#0f2744", borderRadius: 10, padding: 10, alignItems: "center", marginTop: 4 },
  primaryTxt: { color: "#fff", fontWeight: "700" },
});
