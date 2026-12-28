# Packing Credit & Interest Subvention Tracker

Part of **Open MSME**, free and open-source tools for micro and small businesses in India and the Philippines: <https://sreenivas-sadhu-prabhakara.github.io/openmsme/>

## What it does

- Records each **packing-credit** (rupee or PCFC) or **post-shipment** drawing against the order or LC it was drawn on, and the account it came from.
- Shows **drawing power** per order: the bank's rupee value less its margin, minus everything drawn. A drawing that would go over is shown to you before it is saved.
- Shows each drawing's **liquidation due date** (disbursal date + period from the sanction letter), flagged amber when near and red when overdue.
- **Matches export proceeds, BRCs and bills** to the advance they repay. The rule: same order, same stage and currency, disbursed on or before the date, a named drawing first, then the oldest. Money that repays nothing, or is left over, is reported loudly and never moved to another order.
- Works out the **interest subvention** on rupee export credit, day by day, per account and month, against the yearly per-IEC cap. Every day it does not count is listed against its reason. It downloads as a CSV working sheet and prints.

Entries are append-only: a correction or void is a new entry with a reason, and the original stays visible, struck through. Balances, headroom and claims are all derived by replaying the log.

## Who it's for

Micro, small and medium exporters, manufacturers or merchants, funding production with pre- and post-shipment credit from one or more banks, who want to stay ahead of liquidation dates and check the subvention their bank passes on.

## The named rules it implements

The catalog entry named the **Interest Equalisation Scheme (IES)**. That scheme has ended ("erstwhile"), so this tool implements its replacement, and the name IES is not used for any figure.

| Rule | Figure used | Source (looked up) |
|---|---|---|
| Interest Subvention for Pre- and Post-Shipment Export Credit, Export Promotion Mission | 2.75% a year on rupee pre- and post-shipment export credit, MSMEs only; PCFC not covered | DGFT Trade Notice No. 20/2025-26, 2 Jan 2026, para 2(i) — [PDF](https://content.dgft.gov.in/Website/dgftprod/fcb26df9-f496-4c26-a4b5-0aaa924d1f39/Trade%20Notice-Interest%20Subvention-signed.pdf), read 29 Dec 2026 |
| Yearly ceiling per exporter (IEC) | Rs 50 lakh per financial year; excess surrendered in the same year | same notice, para 2(ii); surrender in HBP X.4(e) of its Annexure-I |
| Eligible goods | positive list of six-digit HS lines (Annexure-II), shipped as an opt-in import, stamped with its version | same notice, Annexure-II. Its heading says 4,139 lines; its serial numbers run 1 to 4,185, and all 4,185 are shipped (all 4,185 codes re-checked against the PDF in review, 29 Dec 2026) |
| UIN | one per lending bank, per financial year (HBP X.4) | same notice |
| UIN timing | separate UINs for pre- and post-shipment credit; from FY 2026-27, within 15 days of original disbursal; for FY 2025-26 credit, by 31 May 2026; subvention from the disbursal date | DGFT Trade Notice No. 13/2026-27, 14 Jul 2026, **as reported by a secondary source** — [a2ztaxcorp](https://a2ztaxcorp.net/dgft-issues-key-clarifications-on-interest-subvention-support-for-export-credit-under-export-promotion-mission/), read 29 Dec 2026 |
| Enhanced export credit period | up to 450 days, only on credit disbursed up to 30 June 2026, where the bank granted it | RBI (Trade Relief Measures) Directions, 2026 — [RBI](https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=13355), from the catalog's law check of 22 Dec 2026 |
| Ordinary maximum packing-credit period after 30 June 2026 | **none shipped**: not verified; you enter your sanction letter's, and the claim stays DRAFT until you do | — |
| Subvention for days past the due date | **not counted by default**; a setting, labelled "check current rules" | the trade notice does not say |

All statutory figures live in one file, `internal/credit/rules.go`, and in the Settings tab with their sources. Each has a "checked" tick. Changing a figure clears its tick, and until every figure is ticked the claim is stamped **DRAFT** on screen, on the CSV's first line and in its file name. A claim as of a day after today is DRAFT too: it counts days still to come as if nothing were repaid. Rate rows are dated, so a future revision is a new row, not an edit. Every settings change is recorded in a visible history.

The FEMA rule on realising export proceeds (9 months, or 12 for rupee invoicing, from 1 October 2026) belongs to the sibling tool [Export Proceeds Radar (EDPMS/eBRC)](https://sreenivas-sadhu-prabhakara.github.io/export-proceeds-radar-edpms-ebrc/) and is not rebuilt here.

## Install and run

Go 1.25 or later, standard library only:

```sh
go build -o packing-credit-interest-equalisation .
./packing-credit-interest-equalisation                      # http://127.0.0.1:8080/
./packing-credit-interest-equalisation -addr 127.0.0.1:8137 -data ~/export-credit.json
go test ./...
```

Start under **Settings & rules**: add your accounts (one per bank account, marked pre- or post-shipment), record each UIN, load the positive HS list, tick the MSME confirmation, and check and tick each figure. Then record orders, drawings and liquidations under **Record**.

## Where the data lives, and who can read it

One JSON file at the `-data` path (default `./packing-credit-interest-equalisation-data.json`), written atomically with mode 0600: readable by your own user account on this machine, by an administrator of the machine, and by anyone you give a copy to. It holds account labels, bank names, UINs, order references, amounts and dates. It does not ask for account numbers, PAN or IEC. An empty, cut-off or hand-rearranged file, or one this tool did not write, is refused at start-up rather than opened as empty. The tool binds to loopback and makes no outbound network call.

## Scope and accuracy (what it does NOT do)

- It does **not** produce the RBI or DGFT claim format. The CSV is this tool's own working sheet and says so. Banks pass the subvention on upfront and claim it from RBI; use this to check them.
- It does **not** price the interest your bank charges on an overdue advance. It flags the drawing and tells you to read your sanction letter.
- It does **not** check the overall sanctioned limit of an account, only drawing power per order.
- Drawing-power headroom counts **everything ever drawn** against the order, repaid or not. Your bank may restore headroom as you repay. This tool does not, so it never shows more headroom than you have.
- The oldest-first matching of proceeds to drawings is this tool's convention. Your bank may apply proceeds differently; name the drawing when it does.
- UIN timing is not checked for credit carried into a later financial year: only that a UIN for that year exists.
- The HS list shipped is the one published on 2 January 2026. Later amendments were not checked.
- It does not make anyone eligible for anything. It is a checking aid, not advice.

MIT licensed.
