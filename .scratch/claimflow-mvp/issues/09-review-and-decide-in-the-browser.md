# 09: Review and decide cases in the browser

**What to build:** A reviewer opens a web page, finds a case, sees all its evidence in one place and records a decision. The pages come from the same Go service.

**Blocked by:** 05, 07

**Status:** ready-for-agent

- [ ] The landing page shows recent cases with their status and recommendation
- [ ] A case page shows the invoice beside the booking, rule flags, exception report, extraction, recommendation, audit history and LLM usage
- [ ] The quoted clause is highlighted in the report when verified, and clearly marked when it is not
- [ ] Status updates appear without refreshing, and updating stops once triage finishes
- [ ] A reviewer can log in, decide and log out
- [ ] The decision form asks for a reason only when one is required, and shows server errors clearly
- [ ] A case decided by someone else in the meantime shows the existing decision
- [ ] Exception reports and quotes are escaped, so text containing HTML or scripts is shown as plain text
- [ ] Pages work on a phone and with a keyboard
- [ ] Page assets are part of the service and load nothing from other sites
- [ ] The full path is checked in a real browser
