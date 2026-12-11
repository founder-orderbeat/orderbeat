// Rep-facing text in English and Hindi (roadmap item 16). Add a language by
// adding one more column; the regional language after Hindi is still to be
// chosen, so only "en" and "hi" ship today.

export type Lang = "en" | "hi";

const STRINGS = {
  todaysPlan: { en: "Today's plan", hi: "आज का प्लान" },
  coveringFor: { en: "Covering for", hi: "इनकी जगह" },
  noPlan: { en: "No shops planned for today. Pull down to refresh.", hi: "आज कोई दुकान तय नहीं है। रिफ्रेश के लिए नीचे खींचें।" },
  worthAVisit: { en: "Worth a visit (other beats)", hi: "दूसरी बीट पर ज़रूरी दुकानें" },
  due: { en: "Due", hi: "बकाया" },
  reorderDue: { en: "Reorder due", hi: "ऑर्डर का समय" },
  useSuggested: { en: "Use suggested cart", hi: "सुझाया हुआ ऑर्डर लें" },
  usualOrder: { en: "Usual order", hi: "हमेशा का ऑर्डर" },
  popularNearby: { en: "Popular nearby", hi: "आस-पास लोकप्रिय" },
  notRelevant: { en: "Not relevant", hi: "ज़रूरी नहीं" },
  outOfStock: { en: "Out of stock", hi: "स्टॉक में नहीं" },
  recordReturn: { en: "Record return", hi: "वापसी दर्ज करें" },
  returnReason: { en: "Reason", hi: "कारण" },
  DAMAGED: { en: "Damaged", hi: "टूटा-फूटा" },
  EXPIRED: { en: "Expired", hi: "एक्सपायर" },
  UNSOLD: { en: "Unsold", hi: "नहीं बिका" },
  WRONG_ITEM: { en: "Wrong item", hi: "गलत माल" },
  OTHER: { en: "Other", hi: "अन्य" },
  save: { en: "Save", hi: "सेव करें" },
  searchItems: { en: "Search item (e.g. tata tea 500)", hi: "सामान खोजें (जैसे tata tea 500)" },
  confirmOrder: { en: "Confirm Order", hi: "ऑर्डर पक्का करें" },
  confirmAndInvoice: { en: "Confirm and make invoice", hi: "पक्का करें और बिल बनाएँ" },
  total: { en: "Total", hi: "कुल" },
  cartEmpty: { en: "Add at least one item to the order.", hi: "ऑर्डर में कम से कम एक सामान जोड़ें।" },
  orderQueued: { en: "Offline: order saved and will be sent when online.", hi: "ऑफ़लाइन: ऑर्डर सेव हुआ, नेट आने पर भेजा जाएगा।" },
  kpiTitle: { en: "This month", hi: "इस महीने" },
  ORDER_VALUE: { en: "Order value", hi: "ऑर्डर राशि" },
  SHOPS_COVERED: { en: "Shops covered", hi: "दुकानें कवर" },
  COLLECTIONS: { en: "Collections", hi: "वसूली" },
  NEW_OUTLETS: { en: "New outlets", hi: "नई दुकानें" },
  LINES_PER_ORDER: { en: "Lines per order", hi: "प्रति ऑर्डर आइटम" },
  ORDERS: { en: "Orders", hi: "ऑर्डर" },
  language: { en: "हिंदी", hi: "English" },
  tabBeat: { en: "Beat", hi: "बीट" },
  tabOrder: { en: "Order", hi: "ऑर्डर" },
  tabExpense: { en: "Expense", hi: "खर्च" },
  tabPending: { en: "Pending", hi: "बाकी" },
  speakOrder: { en: "Speak or type the order (tap 🎤 on the keyboard)", hi: "ऑर्डर बोलें या लिखें (कीबोर्ड पर 🎤 दबाएं)" },
  readOrder: { en: "Read order", hi: "ऑर्डर पढ़ें" },
  readNeedsNet: { en: "Reading a spoken order needs internet. Your text is kept; add items by search meanwhile.", hi: "बोले गए ऑर्डर के लिए नेट चाहिए। आपका लिखा सेव है; तब तक खोज से सामान जोड़ें।" },
  linesAdded: { en: "lines added", hi: "आइटम जोड़े गए" },
  toPick: { en: "to pick", hi: "चुनने बाकी" },
  pickItem: { en: "which item?", hi: "कौन सा सामान?" },
  nextSlab: { en: "Scheme", hi: "स्कीम" },
  needsNet: { en: "This needs internet.", hi: "इसके लिए नेट चाहिए।" },
  reorderLink: { en: "Send reorder link", hi: "रीऑर्डर लिंक भेजें" },
  myDay: { en: "Share my day", hi: "आज का सार भेजें" },
  shelfPhoto: { en: "Shelf photo", hi: "शेल्फ फोटो" },
  readingShelf: { en: "Reading the shelf…", hi: "शेल्फ पढ़ रहे हैं…" },
  shelfLow: { en: "Low on the shelf, added to cart", hi: "शेल्फ पर कम, कार्ट में जोड़ा" },
  shelfNothing: { en: "Nothing from our catalogue looks low.", hi: "हमारा कोई सामान कम नहीं दिख रहा।" },
} as const;

export type StringKey = keyof typeof STRINGS;

export function t(lang: Lang, key: StringKey): string {
  return STRINGS[key][lang] ?? STRINGS[key].en;
}

/** Whether a key exists (for dynamic keys such as KPI or reason codes). */
export function has(key: string): key is StringKey {
  return key in STRINGS;
}
