<?php
declare(strict_types=1);

use QNext\Ops\AtomicFile;
use QNext\Ops\StorageDays;
use QNext\Ops\StoragePolicy;

require_once dirname(__DIR__) . '/src/AtomicFile.php';
require_once dirname(__DIR__) . '/src/StorageDays.php';
require_once dirname(__DIR__) . '/src/StoragePolicy.php';

function checkStorage(bool $ok, string $message): void {
    if (!$ok) { fwrite(STDERR, $message . PHP_EOL); exit(1); }
}
$root = sys_get_temp_dir() . '/qnext-days-' . bin2hex(random_bytes(4));
$symbol = 'QNEXT_NIFTY-SYN+';
$date = '2025-01-10';
$dayRoot = $root . '/storage/market/' . $symbol;
mkdir($dayRoot . '/1m/2025/01', 0750, true);
mkdir($dayRoot . '/15s/2025/01', 0750, true);
file_put_contents($dayRoot . '/1m/2025/01/' . $date . '.jsonl', "abc\n");
file_put_contents($dayRoot . '/15s/2025/01/' . $date . '.jsonl', "abcd\n");
touch($dayRoot . '/1m/2025/01/' . $date . '.jsonl', time() - 3600 * 72);
touch($dayRoot . '/15s/2025/01/' . $date . '.jsonl', time() - 3600 * 72);

$disabled = new StorageDays($root);
checkStorage($disabled->inventory($symbol)['actions_enabled'] === false, 'Actions must be disabled by default.');
try {
    $disabled->quarantine($symbol, $date, true);
    checkStorage(false, 'Default quarantine must be disabled.');
} catch (RuntimeException $e) {
    checkStorage(str_contains($e->getMessage(), 'disabled'), 'Expected feature gate.');
}
$days = new StorageDays($root, true);
$listing = $days->inventory($symbol);
checkStorage($listing['complete'] === true && count($listing['days']) === 1, 'Expected single day.');
checkStorage($listing['days'][0]['files'] === 2 && !$listing['days'][0]['removal_eligible'] && $listing['days'][0]['core_candles_protected'], 'Core candle days must be protected.');
try { $days->quarantine($symbol, $date, true); checkStorage(false, 'Core day must not move'); } catch (RuntimeException $e) { checkStorage(str_contains($e->getMessage(), 'Core 1s'), 'Expected core guard'); }
checkStorage(file_exists($dayRoot . '/1m/2025/01/' . $date . '.jsonl') && file_exists($dayRoot . '/15s/2025/01/' . $date . '.jsonl'), 'Mixed day must remain intact.');
// Exercise the existing reversible operation on a derived-only day.
$date = '2025-01-11';
file_put_contents($dayRoot . '/15s/2025/01/' . $date . '.jsonl', "derived\n");
touch($dayRoot . '/15s/2025/01/' . $date . '.jsonl', time() - 3600 * 72);
checkStorage($days->inventory($symbol)['days'][0]['removal_eligible'], 'Derived-only day remains eligible for reversible quarantine.');
$days->keep($symbol, $date, true);
checkStorage($days->inventory($symbol)['days'][0]['kept'], 'Keep must be persistent.');
try { $days->quarantine($symbol, $date, true); checkStorage(false, 'Kept day must be protected'); } catch (RuntimeException $e) { checkStorage(str_contains($e->getMessage(), 'Keep'), 'Expected keep guard'); }
$days->keep($symbol, $date, false);
try { $days->quarantine($symbol, $date, false); checkStorage(false, 'Market Core must be stopped'); } catch (RuntimeException $e) { checkStorage(str_contains($e->getMessage(), 'stopped'), 'Expected running-core guard'); }
$days->quarantine($symbol, $date, true);
checkStorage($days->inventory($symbol)['days'][0]['state'] === 'quarantined', 'Quarantine must be visible.');
checkStorage(!file_exists($dayRoot . '/15s/2025/01/' . $date . '.jsonl'), 'Active derived-only day should be absent.');
$days->restore($symbol, $date, true);
checkStorage($days->inventory($symbol)['days'][0]['state'] === 'active', 'Restore must be visible.');
try { $days->keep('../escape', $date, true); checkStorage(false, 'Traversal should fail'); } catch (RuntimeException) {}
try { $days->quarantine($symbol, date('Y-m-d'), true); checkStorage(false, 'Recent day must be protected'); } catch (RuntimeException) {}
foreach (['1s', '5s'] as $tf) {
    $path = $dayRoot . '/' . $tf . '/2025/01';
    mkdir($path, 0750, true);
    file_put_contents($path . '/2025-01-12.jsonl.gz', 'fixture');
    touch($path . '/2025-01-12.jsonl.gz', time() - 3600 * 72);
    try { $days->quarantine($symbol, '2025-01-12', true); checkStorage(false, 'Core compressed day must not move'); } catch (RuntimeException $e) { checkStorage(str_contains($e->getMessage(), 'Core 1s'), 'Expected compressed core guard'); }
    checkStorage(file_exists($path . '/2025-01-12.jsonl.gz'), 'Compressed core file must remain.');
}
$date = '2025-01-10';
$manual = $days->inventory($symbol);
$matches = array_values(array_filter($manual['days'], static fn ($row) => $row['date'] === $date));
checkStorage($matches[0]['protected'] && $matches[0]['manual_remove_eligible'], 'Protected core day must allow manual removal.');
try { $disabled->queueManualRemove($symbol, $date, true); checkStorage(false, 'Host gate required'); } catch (RuntimeException) {}
try { $days->queueManualRemove($symbol, gmdate('Y-m-d', time()-15*86400), false); checkStorage(false, 'Retained candle dates require stopped maintenance'); } catch (RuntimeException) {}
$days->keep($symbol, $date, true);
try { $days->queueManualRemove($symbol, $date, true); checkStorage(false, 'Keep must block manual removal'); } catch (RuntimeException) {}
$days->keep($symbol, $date, false);
try { $days->queueManualRemove($symbol, gmdate('Y-m-d', time()-10*86400), true); checkStorage(false, 'Ten-day boundary must be protected'); } catch (RuntimeException) {}
$request = $days->queueManualRemove($symbol, $date, false);
checkStorage($request['state'] === 'QUEUED', 'Manual removal must queue for supervisor, not delete in PHP.');
checkStorage(file_exists($dayRoot . '/1m/2025/01/' . $date . '.jsonl'), 'Queue must not delete core files.');
checkStorage($days->inventory($symbol)['manual_remove']['state'] === 'QUEUED', 'Queued state visible.');
$manualOnly = new StorageDays($root, false, true);
checkStorage($manualOnly->inventory($symbol)['manual_actions_enabled'] === true, 'Manual deletion permission is independent of legacy gate.');
checkStorage($manualOnly->inventory($symbol)['actions_enabled'] === false, 'Legacy gate must remain disabled.');
// Clear the fixture queue to test a distinct optional dataset request.
unlink($root . '/run/storage-manual-remove.json');
$optional = $manualOnly->queueManualRemove('raw', $date, true, 'raw');
checkStorage($optional['scope'] === 'raw' && $optional['state'] === 'QUEUED', 'Raw request must be queued without touching files.');
try { $manualOnly->queueManualRemove('recovery', $date, true, 'recovery'); checkStorage(false, 'Recovery scope forbidden'); } catch (RuntimeException) {}
unlink($root . '/run/storage-manual-remove.json');
try { $disabled->queueRecycle(); checkStorage(false, 'Disabled manual permission must block recycle'); } catch (RuntimeException) {}
$recycle = $manualOnly->queueRecycle();
checkStorage($recycle['scope'] === 'recycle' && $recycle['state'] === 'QUEUED', 'Recycle queues without a stop request.');
checkStorage($recycle['date'] === gmdate('Y-m-d', time()-29*86400), '30 calendar day cutoff.');
checkStorage($manualOnly->inventory($symbol)['manual_pending'] === true, 'Pending recycle is visible.');
try { $manualOnly->queueRecycle(); checkStorage(false, 'Pending recycle must not be overwritten'); } catch (RuntimeException) {}
checkStorage(file_exists($dayRoot . '/1m/2025/01/2025-01-10.jsonl'), 'Queue must not unlink files.');
checkStorage($recycle['include_expired_recovery'] === false, 'Legacy consent must exclude recovery.');
$recycle['state'] = 'WAITING_FOR_STOP';
file_put_contents($root . '/run/storage-manual-remove.json', json_encode($recycle));
$extended = $manualOnly->queueRecycle(true);
checkStorage($extended['include_expired_recovery'] === true && $extended['state'] === 'QUEUED', 'New explicit confirmation can upgrade a waiting legacy request.');
$extended['state'] = 'WAITING_FOR_WRITERS';
$extended['deleted_files'] = 3;
$extended['reclaimed_bytes'] = 4096;
file_put_contents($root . '/run/storage-manual-remove.json', json_encode($extended));
$retry = $manualOnly->queueRecycle(true);
checkStorage($retry['state'] === 'QUEUED' && $retry['deleted_files'] === 3 && $retry['reclaimed_bytes'] === 4096, 'Confirmed retry preserves same-cutoff progress.');
file_put_contents($root . '/run/cron-heartbeat', 'fixture');
file_put_contents($root . '/run/storage-recycle-dispatch.json', json_encode(['protocol' => 2, 'state' => 'BINARY_MISMATCH', 'checked_at' => gmdate('c')]));
$receiptOnly = $manualOnly->operationStatus();
checkStorage($receiptOnly['manual_actions_enabled'] === true && $receiptOnly['manual_pending'] === true, 'Receipt-only endpoint exposes authorized pending cleanup.');
checkStorage(!isset($receiptOnly['days'], $receiptOnly['symbols']), 'Receipt-only response excludes inventory.');
checkStorage($disabled->operationStatus()['manual_actions_enabled'] === false, 'Receipt-only endpoint preserves disabled host permission.');
$dispatch = $manualOnly->inventory($symbol)['recycle_dispatch'];
checkStorage($dispatch['state'] === 'BINARY_MISMATCH' && $dispatch['heartbeat_age_seconds'] !== null, 'Supervisor blocker visible.');
$policy = new StoragePolicy($root);
$snapshot = $policy->snapshot();
$changed = $policy->save(array_replace($snapshot['policy'], ['online_recycle_daily' => true,
    'expected_version' => $snapshot['version'], 'confirm' => 'APPLY STORAGE POLICY']), true, true);
checkStorage($changed['online_recycle_daily'] === true, 'Revision-checked daily recycle policy saves.');
$staleRejected = false;
try {
    $policy->save(array_replace($snapshot['policy'], ['expected_version' => $snapshot['version'],
        'confirm' => 'APPLY STORAGE POLICY']), true, true);
} catch (RuntimeException $e) {
    $staleRejected = str_contains($e->getMessage(), 'reload');
}
checkStorage($staleRejected && $policy->read() === $changed, 'Stale storage edit cannot undo newer retention settings.');
// Permanent mode must override even an explicitly enabled destructive gate.
touch($root . '/config/canonical-candles-permanent');
$protected = $manualOnly->inventory($symbol);
checkStorage($protected['permanent_market_history'] && $manualOnly->operationStatus()['permanent_market_history'], 'Permanent mode must be visible.');
foreach ($protected['days'] as $row) {
    checkStorage(!$row['manual_remove_eligible'] && !$row['removal_eligible'], 'Permanent days must not be eligible for removal.');
}
unlink($root . '/run/storage-manual-remove.json');
foreach ([fn () => $manualOnly->queueRecycle(true), fn () => $manualOnly->queueManualRemove($symbol, $date, true),
          fn () => $days->quarantine($symbol, $date, true)] as $action) {
    $blocked = false;
    try { $action(); } catch (RuntimeException $e) { $blocked = str_contains($e->getMessage(), 'Permanent'); }
    checkStorage($blocked, 'Permanent policy must reject destructive candle operations.');
}
checkStorage($manualOnly->queueManualRemove('raw', $date, true, 'raw')['state'] === 'QUEUED', 'Optional raw cleanup remains independent.');
echo "storage-days OK\n";
