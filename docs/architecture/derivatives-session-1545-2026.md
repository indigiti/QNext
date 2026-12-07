# December 7 2026 CAS 2.0 session migration (foundation)

Sources: NSE/FAOP/77356 (6 November 2026), BSE notice 20261125-25 (25 November 2026).

Regular cash index candles end at 15:30 IST. Derivatives segment closes at 15:30 before August 3, at 15:40 from August 3 through December 6, and at 15:45 from December 7. Index derivative contracts expiring on the trading date close at 15:30 under the new regime; stock derivatives are not subject to this exception.

This foundation centralizes segment close, extends normal-day synthetic candles and watchdogs, and guards expiry-day source updates in auto legs, shared SYN+ and the index futures proxy. It does not introduce automatic intraday expiry rollover or alter either synthetic formula.

Release blockers: contract-aware candle calendar, carry-forward suppression and rollup finalization at expiry cutoff; historical expiry identity and backfill certification; CAS phase classification and official settlement separation; audit legacy paths and admin status; 2027 exchange calendars; actual staged feed verification at 15:30 and 15:45. Do not deploy this foundation as full CAS 2.0 certification.
