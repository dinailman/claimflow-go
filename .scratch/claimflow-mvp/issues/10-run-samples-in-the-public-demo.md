# 10: Run sample cases in the public demo

**What to build:** A hiring manager clicks a sample on the landing page and watches it go through triage, without setup and without a live LLM call. Demo mode keeps the public site free and protected from abuse.

**Blocked by:** 08, 09

**Status:** ready-for-agent

- [ ] The landing page offers samples for a clean invoice, duplicate, overcharge, damage, conflicting evidence and LLM failure
- [ ] Each sample gives the same result however often it is run
- [ ] Each run creates its own booking, and the duplicate sample creates its own earlier invoice
- [ ] Sample extractions come from responses recorded from the real model and are labelled as recorded; the LLM failure is labelled as simulated
- [ ] Demo mode never makes a live LLM call and does not need an API key
- [ ] Demo mode refuses custom submissions and explains that they work locally
- [ ] Visitors are limited to 10 submissions per hour each and 200 per day in total by default, both configurable, with a clear message at the limit
- [ ] A visitor cannot get around the limit by sending a fake forwarded address
- [ ] The login page shows a demo account, which can decide cases and do nothing else
- [ ] The landing page links to the eval results and warns about the slow first load
