# Universal console foundation (Phase 2 / Phase 3 increment)

The new authenticated overview and market directory replace the primary overview presentation with compact runtime evidence and navigation. Existing specialist pages remain reachable, including market configuration, history recovery, retention, diagnostics, indicators, intelligence, release and security. The directory has local search, categories and pagination, and reads actual registered instruments and existing authenticated status APIs only when selected or refreshed.

Candidate entries are a planning catalog from the approved mock, not a live list of exchanges or an entitlement assertion. No new exchange or provider is enabled automatically. No credential values are requested. Supported existing activation actions remain in their validated specialist pages. The directory does not yet discover every instrument from every provider, implement independent symbol toggles, implement bulk mutation, or add new certified feed adapters.

The new overview reuses existing bounded flow polling and labels unavailable signals as unknown. No additional storage scan is introduced on overview entry. Existing session/authentication and service control semantics remain intact.

Remaining release gates: CF02–CF12 live evidence; provider-specific catalog and subscription capacity contracts; revision-safe symbol policy and routing API; adapter certification; specialist UI migration to the approved mock; browser and runtime acceptance, CI, and DigiOps staging deployment. Do not remove legacy controls until parity is established.
