# QNeXT multi-AI contribution and incident protocol

This protocol gives every AI contributor one shared source of truth, a conflict-free work process and an auditable handoff. It supplements the repository rules; it does not replace them.

## 1. Establish the working baseline

Before proposing or editing a change:

1. Read the root `AGENTS.md`, any closer `AGENTS.md` files, `docs/architecture/engineering-standards.md`, and the relevant architecture, operational and release documents.
2. Record the full 40-character base commit, branch, task objective and affected paths in the shared task record (the existing GitHub issue or PR, or the coordinator’s written handoff).
3. Inspect the current source, callers/contracts, tests and CI/release gates at that exact commit. Treat older AI notes and screenshots as leads, not current source evidence.
4. State which parts are source-verified, inferred, or require staging/production evidence.

## 2. Coordinate ownership

- Assign one human or AI coordinator per task. The coordinator maintains the task record, defines acceptance criteria and assigns each contributor a file/path scope.
- Each contributor works on a named branch based on the recorded base commit. Do not commit directly to `main`.
- Do not have contributors edit the same file at the same time. If the scope overlaps, the coordinator serializes that work and names the next owner.
- Keep changes limited to the assigned scope. Before expanding scope, update the shared task record and coordinate the handoff.
- Do not send credentials, tokens, private customer data or unredacted production logs to an AI. Use approved tools and sanitized diagnostic evidence. Do not send repository source or graph artifacts to external models or install unapproved hooks/tools.

## 3. Use a standard handoff

Every contributor handoff must include:

- Task and assigned scope
- Branch name, base SHA and latest head SHA
- Files changed and the reason for each change
- Commands/checks run and their result; clearly say when checks were not run
- Evidence links or exact file/function references
- Remaining risks, unanswered questions and the next requested action

The next contributor must verify the stated head SHA is still current before editing. If the base or relevant files changed, reconcile the difference before continuing; do not overwrite newer work.

## 4. Verify and release

- Add or change tests that cover the behavior and failure modes for code changes. Run the applicable repository checks and report exact results; never describe unrun checks as passing.
- Review the final diff against the task scope, architecture ownership, data integrity, security and release constraints.
- Require CI to pass on the exact proposed commit. Preserve required staging/browser checks and artifact verification from the engineering standards.
- A green CI run, source review, or packaged artifact is not live deployment or production certification.
- Deploy, activate, restart services, alter production configuration, or mutate live data only through the documented release path and with explicit authorization.

## 5. Market Core persistence incident workflow

Use this workflow for a full persistence queue, rising retries, prolonged active write, stale candles or `/ready` failure:

1. Record UTC observation time, exact runtime commit/version, instrument/timeframe, `/health`, `/ready` response and reason list. Capture the authenticated persistence status, including queued/capacity, pending, active operation/start time, flush lag, write retries, errors and last error. Redact secrets.
2. Capture the corresponding Market Core logs and read-only filesystem evidence for the configured storage path: mount/device state, free bytes, free inodes, permissions/ownership and any I/O or lock errors. Record provider tick timestamps separately from accepted/persisted candle timestamps.
3. Preserve the evidence before recovery. Do not delete or rewrite history, disable readiness, raise queue limits, or restart a process with pending in-memory writes as a diagnostic shortcut. First establish whether the independent durable admission journal is configured, healthy and contains the accepted pending records.
4. Separate observations from cause. A blocked writer can fill the bounded queue and backpressure candle submission; this explains a stall but does not identify why the filesystem write failed. Root cause requires the actual error and host evidence.
5. Make the smallest scoped repair after the cause is established. Preserve accepted candle data and existing backpressure/durability guarantees. Add focused regression coverage for the reproduced storage error, queue saturation, recovery/drain and restart/journal behavior.
6. Certify recovery on staging with the approved exact artifact: verify the real error clears, queue and pending counts drain, retry/error counters stop increasing, active instruments receive fresh provider observations, candles advance, and recoverable history gaps are reconciled. Record the observation window and evidence. Never claim production stability from a restart or a synthetic test alone.

If a required runtime artifact or permission is unavailable, mark the task blocked and hand off the exact missing evidence; do not guess the root cause.
