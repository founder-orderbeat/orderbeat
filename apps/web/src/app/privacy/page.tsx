import type { Metadata } from "next";

export const metadata: Metadata = { title: "Privacy policy · OrderBeat" };

const SECTIONS: { title: string; text: string[] }[] = [
  {
    title: "Who this is for",
    text: [
      "OrderBeat is used by distributors and their staff to take orders, visit shops and collect payments. Your employer (the distributor) decides who gets an account and what it is used for. OrderBeat keeps the information on their behalf.",
    ],
  },
  {
    title: "What we collect",
    text: [
      "Account: your name, mobile number, role and the company you work for. Your mobile number is used to send a sign-in code.",
      "Location: when you check in, place an order or record a visit in the app, its position is used to confirm that you are at the shop, and is saved with the order or visit. The app reads your location only while you are using it.",
      "Photos: pictures you choose to take, such as a closed shop, a shelf or a delivery.",
      "Work records: the orders, payments, visits, expenses and messages you enter, and the customers' business details they relate to.",
      "Device: a name for your phone and when it last connected, so that your company can sign it out.",
    ],
  },
  {
    title: "How it is used",
    text: [
      "To run the service for your company: showing your work to its managers and office staff, and sending orders and payments to its accounting software.",
      "We do not sell this information, and the app has no advertising.",
    ],
  },
  {
    title: "Who else handles it",
    text: [
      "Companies that help us run OrderBeat: cloud hosting, the service that sends sign-in codes by SMS, and, if your company uses the AI features, the provider that processes the text or photo you submit to them.",
      "We also share information when the law requires it.",
    ],
  },
  {
    title: "Security",
    text: ["Information is encrypted on its way between your phone and our servers. Each company's records are kept apart from every other company's."],
  },
  {
    title: "How long it is kept, and deleting it",
    text: [
      "Records are kept while your company uses OrderBeat, and afterwards for as long as tax and accounting law requires.",
      "To have your account deleted, ask your company's OrderBeat administrator, or write to us at the email address on OrderBeat's Google Play page with your name, mobile number and company. Your account is closed and your personal details removed. Orders and payments you recorded belong to your company's accounts and may be kept.",
    ],
  },
  { title: "Contact", text: ["Write to the email address on OrderBeat's Google Play page."] },
];

export default function PrivacyPage() {
  return (
    <main className="mx-auto max-w-2xl px-5 py-12">
      <h1 className="text-3xl font-semibold text-slate-900">Privacy policy</h1>
      <p className="mt-2 text-sm text-slate-500">Last updated 11 December 2026</p>
      {SECTIONS.map((s) => (
        <section key={s.title} className="mt-8">
          <h2 className="text-lg font-semibold text-slate-900">{s.title}</h2>
          {s.text.map((t) => (
            <p key={t} className="mt-2 text-[15px] leading-7 text-slate-700">{t}</p>
          ))}
        </section>
      ))}
    </main>
  );
}
