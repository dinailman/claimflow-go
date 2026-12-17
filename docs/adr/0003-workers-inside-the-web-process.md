# Run workers inside the web process

The API and the triage workers run in one Go process because the demo is hosted on a single free Render service, which sleeps after 15 idle minutes. Triage pauses while it sleeps, but queued jobs are safe in PostgreSQL and resume on the next visit.

## Consequences

- Workers do not poll while idle, so the hosted database can suspend too. They wake on submission, at startup, and on a timer only while a retry or lease is outstanding.
- The API and workers cannot scale separately. Splitting them means another entry point plus a cross-process wake-up such as `LISTEN/NOTIFY`; the queue itself would not change.
- A process only knows about jobs it has seen. While two overlap during a deploy, a case the old one accepts or releases after the new one last looked waits for the next submission or start. `LISTEN/NOTIFY` would close that gap too.
