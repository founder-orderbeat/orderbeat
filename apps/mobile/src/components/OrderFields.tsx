import React from "react";
import { StyleSheet, Text, TextInput, TouchableOpacity, View } from "react-native";

export interface OrderField {
  id: string;
  label: string;
  kind: "TEXT" | "NUMBER" | "DATE" | "YESNO" | "LIST";
  options: string[];
  required: boolean;
}

/** The first field still to fill in or filled in wrongly, as a message; "" when all is well. */
export function orderFieldProblem(fields: OrderField[], values: Record<string, string>): string {
  for (const f of fields) {
    const v = (values[f.id] || "").trim();
    if (!v && f.required) return `${f.label} is required.`;
    if (v && f.kind === "NUMBER" && !Number.isFinite(Number(v))) return `${f.label} must be a number.`;
    if (v && f.kind === "DATE" && !validDate(v)) return `${f.label} must be a date like 2026-12-31.`;
  }
  return "";
}

function validDate(v: string): boolean {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(v)) return false;
  const d = new Date(`${v}T00:00:00Z`);
  return !Number.isNaN(d.getTime()) && d.toISOString().slice(0, 10) === v;
}

/** The company's own fields on an order. */
export function OrderFields({ fields, values, onChange }: {
  fields: OrderField[];
  values: Record<string, string>;
  onChange: (values: Record<string, string>) => void;
}) {
  const set = (id: string, v: string) => onChange({ ...values, [id]: v });
  return (
    <View style={{ gap: 8 }}>
      {fields.map((f) => {
        const choices = f.kind === "YESNO" ? ["Yes", "No"] : f.kind === "LIST" ? f.options : null;
        return (
          <View key={f.id}>
            <Text style={styles.label}>{f.label}{f.required ? " *" : ""}</Text>
            {choices ? (
              <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 6 }}>
                {choices.map((c) => {
                  const on = values[f.id] === c;
                  return (
                    <TouchableOpacity key={c} style={[styles.choice, on && styles.on]} accessibilityRole="button" accessibilityState={{ selected: on }} onPress={() => set(f.id, on ? "" : c)}>
                      <Text style={styles.choiceTxt}>{c}</Text>
                    </TouchableOpacity>
                  );
                })}
              </View>
            ) : (
              <TextInput
                style={styles.input}
                value={values[f.id] || ""}
                onChangeText={(v) => set(f.id, v)}
                keyboardType={f.kind === "NUMBER" ? "numeric" : "default"}
                placeholder={f.kind === "DATE" ? "YYYY-MM-DD" : undefined}
                maxLength={200}
                accessibilityLabel={f.label}
              />
            )}
          </View>
        );
      })}
    </View>
  );
}

const styles = StyleSheet.create({
  label: { fontSize: 12, fontWeight: "600", color: "#334155", marginBottom: 4 },
  input: { borderWidth: 1, borderColor: "#cbd5e1", borderRadius: 8, paddingHorizontal: 10, paddingVertical: 8, fontSize: 14, backgroundColor: "#fff" },
  choice: { borderWidth: 1, borderColor: "#cbd5e1", borderRadius: 8, paddingHorizontal: 12, paddingVertical: 8, backgroundColor: "#fff" },
  on: { borderColor: "#0f766e", backgroundColor: "#ccfbf1" },
  choiceTxt: { fontSize: 13, color: "#0f172a" },
});
