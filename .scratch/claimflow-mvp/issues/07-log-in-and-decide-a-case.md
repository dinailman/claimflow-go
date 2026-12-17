# 07: Log in and decide a case

**What to build:** A reviewer logs in and approves or disputes a triaged case through the API. The decision is final, tied to their account and recorded in the audit history.

**Blocked by:** 01

**Status:** ready-for-agent

- [ ] A reviewer can log in and out, and an operator can create a reviewer account
- [ ] Deciding without logging in returns 401; reading cases needs no login
- [ ] Following an approve or dispute recommendation needs no reason
- [ ] An override or a manual review decision without a reason returns 422
- [ ] Deciding a case that is not yet triaged, or already decided, returns 409
- [ ] Two simultaneous decisions give one success and one 409, with one decision in the audit history
- [ ] The audit history records the reviewer, the recommendation, the decision, the reason and whether it was an override
- [ ] Passwords and session tokens are stored hashed, and sessions expire
- [ ] Logging out ends the session on the server
- [ ] Login failures do not reveal whether the account exists, and attempts are rate limited
- [ ] Session cookies are protected from scripts, and cross-site requests are refused
