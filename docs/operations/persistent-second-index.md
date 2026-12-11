# U07 persistent 1s offset index

Opt-in QNEXT_PERSISTENT_SECOND_INDEX=1. Closed plain 1s partial-day chart
ranges can reuse validated timestamp/revision/byte-offset metadata after
restart. The source is still authoritative: its complete bounded byte
snapshot is hashed on each lookup. A hit avoids parsing every JSON record,
not every disk read. Invalid metadata, changed content, unsupported records,
gzip, references, current day, oversized files and contended requests
fall back to the existing reader. Equal revisions retain last-record-wins.

Eight hashed slots of at most 2 MiB each bound published index storage;
one builder per Store bounds concurrent optional work. Index files are
disposable, not history or backup authority. No canonical data is changed.
This is a plain-1s first increment; compressed history, broader intervals,
staging benchmarks and moving Vela memory windows remain separate.
