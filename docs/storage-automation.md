# Storage automation and recovery contract

The supervisor runs metadata inventory and independent low-priority maintenance periodically. Existing explicitly configured storage policy values are preserved. Default option research persistence is 15s (the underlying live feed and synthetic recovery journal are unchanged); secrets and explicit policy overrides take precedence. The guarded historical reconstruction fallback and weekday 17:15 IST intraday provider reconciliation are enabled by default. Set QNEXT_DERIVED_HISTORY_READS=0 or QNEXT_DAILY_HISTORY_REPAIR=0 to roll back their respective behavior.

## One-time policy configuration

In Admin > Storage policy & automation, enable retention actions only after staging certification and the existing server-side storage action gate. Raw retention inherits its existing setting unless changed; research archive staging defaults to seven days. Log compression occurs only for closed logs; expiry is separately opt-in. Retired Lab experiments and complete dormant Quant training generations may be automatically quarantined after 30 or 90 idle days; certified models, active Shadow-Live experiments and promotion records are protected. Quarantine is reversible and does not reclaim disk space. Permanent purge remains deliberate.

## Research source retirement

Before enabling research_auto_retire, verify all readers can consume archived option research or restore it, and suspend external readers/writers during the offline maintenance window. Provision a dedicated mounted backup filesystem and put its absolute, canonical directory path in the private root config/research-backup-root file (one line, not a symlink). The mount must have a different filesystem device from the QNeXT root; it must remain available and have sufficient free capacity. A separate device is a minimum requirement, not proof of independent disaster recovery. Keep a tested external/offsite backup too.

The independent worker stages one eligible archive and verifies it, copies it to the backup filesystem, verifies both compressed payloads and SHA-256 manifests, and waits for an existing offline maintenance window. The supervisor processes at most one verified source retirement under its lifecycle lock with a bounded timeout; it does not stop or restart QNeXT for storage management. A missing/unverified backup prevents retirement. Status is available under storage policy maintenance; the last retirement report identifies the day, interval and potential savings. Local archive restore continues to use the existing research archive utility. SYN+ recovery journals and canonical candles are not part of research retirement.

## Not yet authorized for automatic deletion

The canonical candle read adapter only reconstructs a missing, closed target day when the entire source session is present. It deliberately leaves longer requests, partial stored days, current-day history and calendar intervals untouched. Canonical gzip read compatibility, calendar parity, full-range reconstruction and safe write suppression must be certified before any automatic candle compression migration or redundant-file deletion. No automatic 5s recovery from 1m data is supported. No production model or active intelligence dataset is purged automatically.
