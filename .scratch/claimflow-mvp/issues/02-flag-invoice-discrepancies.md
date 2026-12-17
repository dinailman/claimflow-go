# 02: Flag duplicates, overcharges and delivery problems

**What to build:** Triage compares each invoice with its booking and earlier cases, and raises rule flags that show their evidence. The recommendation follows from those flags.

**Blocked by:** 01

**Status:** ready-for-agent

- [ ] The same carrier and invoice number raises an exact duplicate flag and recommends dispute, ignoring case and surrounding spaces in the number
- [ ] A different invoice number for an already invoiced booking raises a suspected duplicate flag and recommends manual review
- [ ] An exact duplicate does not also raise a suspected duplicate
- [ ] Duplicate flags identify the earlier case
- [ ] When invoices for one booking arrive at the same time, every one except the first is flagged, and the first is not
- [ ] Billing more than 2% above the agreed rate raises an overcharge flag showing both amounts and recommends dispute; exactly 2% does not
- [ ] The tolerance is configurable and calculated in whole cents
- [ ] Undercharges are visible on the case but not flagged
- [ ] Delivery after the promised date raises a late delivery flag showing both dates and recommends dispute; delivery on the date does not
- [ ] A missing delivery date raises an unconfirmed delivery flag and recommends manual review
- [ ] When several flags apply, the recommendation follows the order in the spec's policy table
- [ ] The rules and policy have fast tests that need no database
