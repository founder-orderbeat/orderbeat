# OrderBeat on Google Play

Package: `com.orderbeat.mobile`. This name is permanent once uploaded.

## Build

From `apps/mobile`, signed in to Expo:
```
npx eas-cli@latest build --platform android --profile preview      # an APK to try on a phone
npx eas-cli@latest build --platform android --profile production   # the AAB for Google Play
```
Expo makes and keeps the signing key. The first AAB is uploaded to Play Console by hand.

## Store listing

- **Name:** OrderBeat
- **Short description:** Take orders, plan shop visits and collect payments on your beat.
- **Full description:**

  OrderBeat is for distributors and their field teams.

  - Take orders at the shop, with your own prices, schemes and units
  - Keep working without a signal: orders wait on the phone and send later
  - See today's shops and what each one usually buys
  - Record payments by cash, UPI or cheque
  - Record deliveries with proof
  - Managers approve orders and see the team's day

  You need an account from your company. To look around first, tap "Try the demo".
- **Category:** Business. **Icon:** [icon-512.png](play-store/icon-512.png)
- **Still needed:** a feature graphic (1024 × 500) and at least two phone screenshots

## App content

- **Privacy policy:** https://app.orderbeat.in/privacy
- **App access** (for Google's reviewers): "Some features are restricted". Instructions: *Tap "Try the demo" on the first screen. No code or password is needed.*
- **Ads:** no. **Target age:** 18 and over. **Government, financial, health app:** no
- **Account deletion:** accounts are made by the customer's administrator, not in the app. Link: https://app.orderbeat.in/privacy

## Data safety (draft: check each answer)

Collected, encrypted in transit, not sold. Deletion can be requested.

| Data | Why | Required |
|---|---|---|
| Name, phone number, user ID | App functionality, account management | Yes |
| Precise and approximate location (only while in use) | App functionality | Optional permission |
| Photos taken in the app | App functionality | Optional |
| Purchase history (the shops' orders), payment records | App functionality | Yes |
| Other user content (notes, messages) | App functionality | Optional |
| Device or other IDs | Account management, security | Yes |
