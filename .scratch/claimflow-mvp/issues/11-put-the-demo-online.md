# 11: Put the demo online

**What to build:** Anyone can open a public link, run a sample and decide it. The README explains the project, the real eval results and the trade-offs in a few minutes.

**Blocked by:** 03, 10

**Status:** resolved

**Needs from the user:** Render, Neon and GitHub accounts, and approval before pushing or deploying.

- [ ] The current free-tier limits of Render and Neon are checked before setup
- [ ] The service runs on Render in demo mode with its database on Neon
- [ ] The running service has only the restricted database login; migrations and seeding are run separately with the owner login
- [ ] No secrets are in the repository or its history
- [ ] CI passes on GitHub, including starting the shipped image
- [ ] Every sample, login and a decision work on the live site
- [ ] The live site works after the service and database have been idle long enough to sleep
- [ ] The database can suspend while the site is idle
- [ ] The README opens with the pitch, live link, demo login and a picture of a case
- [ ] The README publishes eval results with misses, how to run everything, and an architecture diagram
- [ ] The README states the trade-offs: workers in the web process, recorded demo responses, possible repeated LLM calls after a crash, and an audit log that is append-only but not tamper-proof
- [ ] The technical requirements document matches what was built
- [ ] The portfolio index links to the project

## Comments

- 2026-12-22: live at https://claimflow-go.onrender.com and checked end to end: samples, demo login, a decision, custom submissions refused, the visitor address (CF-Connecting-IP cannot be forged; X-Forwarded-For can), and that the service and database sleep when idle.
