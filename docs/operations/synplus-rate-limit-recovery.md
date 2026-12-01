# SYN+ recovery and Upstox rate-limit diagnosis

Keep the current one-socket shared mode. Do not add a parallel collector to
recover a research failure. A standard account has two sockets per user,
including other applications. The mixed-mode key ceilings documented by
Upstox are LTPC 2000, Option Greeks 2000 and Full 1500. REST standard limits
are 50/s, 500/min and 2000/30min per API/user. Account-wide external usage is
not observable by QNeXT.

The default two-expiry research basket has at most 164 contracts (22 Full,
142 Greeks); production overlap is deduplicated. Check actual effective
mode counts, not this estimate. A new research plan is checked against
production demand without changing strikes, expiries or pricing rules.

## Admin checks

- Upstox wire stage, HTTP status, locally applied counts and active flag.
- Research current and next expiry, Full/Greeks desired keys, latest current
  expiry Full frame, contract HTTP status, next retry and restart counts.
- 429: honor Retry-After with at least 60 seconds cooldown. 401/403: at
  least five minutes; check token and permissions. Network and server
  failures use bounded backoff. Do not repeatedly rotate access tokens.
- PLAN_FAILED: verify both expiries and complete call/put pairs.
- CAPACITY_REJECTED: review account and production demand. Never truncate
  the pricing basket or silently raise the documented limit.
- OPTION_FEED_STALE: active session, recent spot but no current expiry
  Full feed for 30 seconds. Release only research ownership, clear
  incomplete research state and retry with a fresh worker after cooldown.
- QUEUE_OVERFLOW or SINK_FAILED: recover only research with fresh mailbox,
  state hub and transient collector state. Persisted candles and chart
  sequence are retained. Missing prices/volume are not fabricated.

After deployment, verify live current and next expiry subscriptions,
fresh option frames, quality GOOD, SYN+ current prices and new 5-second
candles/volume against upstream observations. Check historical gaps
separately. A green CI build or a healthy spot feed does not establish
live SYN+ recovery or prove that Upstox imposed an account block.

Sources: https://upstox.com/developer/api-documentation/v3/get-market-data-feed/
and https://upstox.com/developer/api-documentation/rate-limiting/
