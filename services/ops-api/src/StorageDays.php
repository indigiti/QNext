<?php

declare(strict_types=1);

namespace QNext\Ops;

use FilesystemIterator;
use RuntimeException;
use Throwable;

/**
 * Canonical market-history day inventory and conservative retention controls.
 *
 * Only finalized candle JSONL and compressed JSONL files inside storage/market are managed here.
 * Raw captures, futures-volume-ledger, research, and strategy artifacts are
 * deliberately excluded. No arbitrary filesystem paths are accepted.
 */
final class StorageDays
{
    private const SCHEMA = 'QNEXT.STORAGE.KEEP/1';
    private const MIN_AGE_DAYS = 35;
    private const MANUAL_AGE_DAYS = 10;
    private const MANUAL_FRAMES = ['1s', '5s', '10s', '15s', '30s', '45s', '1m', '2m', '3m', '5m', '10m', '15m', '30m', '45m', '1h', '2h', '3h', '4h'];
    private const CORE_TIMEFRAMES = ['1s', '5s', '1m'];
    private const MAX_SCAN_ENTRIES = 6000;
    private const SCAN_BUDGET_SECONDS = 0.25;
    private const MAX_FILES_PER_ACTION = 64;

    public function __construct(private readonly string $privateRoot, private readonly bool $actionsEnabled = false, private readonly ?bool $manualActionsEnabled = null)
    {
    }

    private function permanentHistory(): bool
    {
        $config = $this->privateRoot . '/config';
        $marker = $config . '/canonical-candles-permanent';
        return is_link($config) || (file_exists($config) && !is_dir($config)) || is_link($marker) || file_exists($marker);
    }

    public function inventory(?string $symbol = null): array
    {
        $market = $this->activeRoot();
        $symbols = $this->symbols();
        if ($symbol === null || $symbol === '') {
            $symbol = $symbols[0] ?? null;
        } elseif (!self::validSymbol($symbol)) {
            throw new RuntimeException('Invalid storage symbol key');
        }
        $permanent = $this->permanentHistory();
        $pins = $this->readPins();
        $days = [];
        $complete = true;
        $entries = 0;
        $started = microtime(true);
        if ($symbol !== null) {
            foreach ([
                ['root' => $market, 'source' => 'active'],
                ['root' => $this->quarantineRoot(), 'source' => 'quarantined'],
            ] as $source) {
                $root = $source['root'] . '/' . $symbol;
                if (!is_dir($root) || is_link($root)) {
                    continue;
                }
                foreach ($this->children($root) as $tf) {
                    if (!$this->withinBudget($started, $entries)) { $complete = false; break; }
                    $entries++;
                    if (!self::validPart($tf) || !is_dir($root . '/' . $tf) || is_link($root . '/' . $tf)) continue;
                    foreach ($this->children($root . '/' . $tf) as $year) {
                        if (!$this->withinBudget($started, $entries)) { $complete = false; break 2; }
                        $entries++;
                        if (!preg_match('/^20[0-9]{2}$/', $year)) continue;
                        $yr = $root . '/' . $tf . '/' . $year;
                        if (!is_dir($yr) || is_link($yr)) continue;
                        foreach ($this->children($yr) as $month) {
                            if (!$this->withinBudget($started, $entries)) { $complete = false; break 3; }
                            $entries++;
                            if (!preg_match('/^(0[1-9]|1[0-2])$/', $month)) continue;
                            $dir = $yr . '/' . $month;
                            if (!is_dir($dir) || is_link($dir)) continue;
                            foreach ($this->children($dir) as $file) {
                                if (!$this->withinBudget($started, $entries)) { $complete = false; break 4; }
                                $entries++;
                                if (!preg_match('/^(\d{4}-\d{2}-\d{2})\.jsonl(?:\.gz|\.ref)?$/', $file, $matches)) continue;
                                $date = $matches[1];
                                if (!self::validDate($date) || substr($date, 0, 4) !== $year || substr($date, 5, 2) !== $month) continue;
                                $path = $dir . '/' . $file;
                                if (is_link($path) || !is_file($path)) continue;
                                $bytes = filesize($path);
                                $mtime = filemtime($path);
                                if ($bytes === false || $mtime === false) continue;
                                if (!isset($days[$date])) {
                                    $days[$date] = ['date' => $date, 'bytes' => 0, 'files' => 0, 'timeframes' => [], 'modified_at' => null, 'active_files' => 0, 'quarantined_files' => 0];
                                }
                                $days[$date]['bytes'] += max(0, $bytes);
                                $days[$date]['files']++;
                                $days[$date]['timeframes'][$tf] = true;
                                $days[$date][$source['source'] . '_files']++;
                                $previous = $days[$date]['modified_at'] === null ? 0 : strtotime($days[$date]['modified_at']);
                                if ($mtime > $previous) $days[$date]['modified_at'] = gmdate('c', $mtime);
                            }
                        }
                    }
                }
            }
        }
        krsort($days);
        $rows = [];
        foreach ($days as $date => $row) {
            $row['timeframes'] = array_keys($row['timeframes']);
            sort($row['timeframes']);
            $row['kept'] = isset($pins[$symbol . '|' . $date]);
            $row['core_candles_protected'] = count(array_intersect(self::CORE_TIMEFRAMES, $row['timeframes'])) > 0;
            $row['protected'] = !$this->oldEnough($date) || $row['core_candles_protected'];
            $row['state'] = $row['active_files'] > 0 && $row['quarantined_files'] > 0
                ? 'mixed' : ($row['active_files'] > 0 ? 'active' : 'quarantined');
            $row['removal_eligible'] = !$permanent && !$row['protected'] && !$row['kept'] && $row['state'] === 'active';
            $row['manual_remove_eligible'] = !$permanent && !$row['kept'] && $row['state'] === 'active'
                && $this->manualOldEnough($date) && count(array_intersect(self::MANUAL_FRAMES, $row['timeframes'])) > 0;
            $rows[] = $row;
        }
        if (count($rows) > 120) $complete = false;
        $report = $this->manualReport();
        return [
            'symbol' => $symbol,
            'symbols' => $symbols,
            'days' => array_slice($rows, 0, 120),
            'complete' => $complete,
            'minimum_age_days' => self::MIN_AGE_DAYS,
            'manual_remove_min_age_days' => self::MANUAL_AGE_DAYS,
            'manual_remove' => $report,
            'manual_pending' => $this->manualPending($report),
            'recycle_dispatch' => $this->recycleDispatch(),
            'actions_enabled' => $this->actionsEnabled,
            'manual_actions_enabled' => $this->manualActionsEnabled ?? $this->actionsEnabled,
            'permanent_market_history' => $permanent,
            'notice' => $permanent ? 'Permanent market history is protected. Blanket expiry, recycle and day quarantine are disabled. Use certified backed-up derived retirement; raw and option cleanup remain independent.' : 'Storage days use UTC date filenames. Market candle JSONL, gzip bases and archive references are managed together. External backup archives are not purged. Quarantine does not reclaim disk space. Core candles are protected from legacy quarantine. Manual Remove permanently deletes selected intraday files older than 10 UTC days, including core candles; Keep prevents removal. Calendar candles and external archives are excluded.',
        ];
    }

    public function keep(string $symbol, string $date, bool $keep): array
    {
        $this->validate($symbol, $date);
        return $this->locked(function () use ($symbol, $date, $keep): array {
            if (!$this->dayFiles($this->activeRoot(), $symbol, $date) &&
                !$this->dayFiles($this->quarantineRoot(), $symbol, $date)) {
                throw new RuntimeException('No matching market history day exists');
            }
            $pins = $this->readPins();
            $key = $symbol . '|' . $date;
            if ($keep) $pins[$key] = true;
            else unset($pins[$key]);
            $kept = [];
            foreach (array_keys($pins) as $entry) {
                $pieces = explode('|', $entry, 2);
                if (count($pieces) === 2 && self::validSymbol($pieces[0]) && self::validDate($pieces[1])) {
                    $kept[] = ['symbol' => $pieces[0], 'date' => $pieces[1]];
                }
            }
            AtomicFile::writeJson($this->pinsPath(), ['schema' => self::SCHEMA, 'kept' => $kept], 0640);
            return ['ok' => true, 'symbol' => $symbol, 'date' => $date, 'kept' => $keep];
        });
    }

    private function manualOldEnough(string $date): bool
    {
        return $date < gmdate('Y-m-d', time() - self::MANUAL_AGE_DAYS * 86400);
    }

    // Lightweight operation evidence; never traverse historical partitions
    // merely to update the command centre.
    public function operationStatus(): array
    {
        $report = $this->manualReport();
        return ['manual_remove' => $report, 'manual_pending' => $this->manualPending($report),
            'manual_actions_enabled' => $this->manualActionsEnabled ?? $this->actionsEnabled,
            'actions_enabled' => $this->actionsEnabled,
            'permanent_market_history' => $this->permanentHistory(),
            'recycle_dispatch' => $this->recycleDispatch()];
    }

    private function manualReport(): ?array
    {
        $path = $this->privateRoot . '/run/storage-manual-remove.json';
        if (is_link(dirname($path)) || is_link($path)) throw new RuntimeException('Unsafe manual removal status path');
        if (!is_file($path)) return null;
        $raw = file_get_contents($path, false, null, 0, 8193);
        $data = $raw !== false && strlen($raw) <= 8192 ? json_decode($raw, true) : null;
        if (!is_array($data) || ($data['schema'] ?? null) !== 'QNEXT.STORAGE.MANUAL_REMOVE/1') {
            throw new RuntimeException('Invalid manual removal status');
        }
        return $data;
    }

    public function queueRecycle(bool $includeExpiredRecovery = false): array
    {
        if (!($this->manualActionsEnabled ?? $this->actionsEnabled)) throw new RuntimeException('Manual removal is disabled by the host.');
        return $this->locked(function () use ($includeExpiredRecovery): array {
            if ($this->permanentHistory()) throw new RuntimeException('Permanent market history blocks blanket recycle. Use separate optional dataset cleanup.');
            $previous = $this->manualReport();
            // Explicit reconfirmation may retry a blocked recycle under the same lock.
            $upgrade = $includeExpiredRecovery && ($previous['scope'] ?? '') === 'recycle'
                && in_array($previous['state'] ?? '', ['WAITING_FOR_STOP', 'WAITING_FOR_WRITERS', 'RECONFIRM_REQUIRED'], true);
            if ($this->manualPending($previous) && !$upgrade) throw new RuntimeException('A removal request is already pending.');
            $cutoff = gmdate('Y-m-d', time() - 29 * 86400);
            $request = ['schema' => 'QNEXT.STORAGE.MANUAL_REMOVE/1', 'state' => 'QUEUED',
                'scope' => 'recycle', 'symbol' => 'all', 'date' => $cutoff, 'requested_at' => gmdate('c'),
                'include_expired_recovery' => $includeExpiredRecovery,
                'reclaimed_bytes' => ($previous['scope'] ?? '') === 'recycle' && ($previous['date'] ?? '') === $cutoff ? (int) ($previous['reclaimed_bytes'] ?? 0) : 0,
                'deleted_files' => ($previous['scope'] ?? '') === 'recycle' && ($previous['date'] ?? '') === $cutoff ? (int) ($previous['deleted_files'] ?? 0) : 0];
            $this->audit('recycle-30-day-request', 'all', $cutoff, 0);
            AtomicFile::writeJson($this->privateRoot . '/run/storage-manual-remove.json', $request, 0640);
            return $request + ['ok' => true];
        });
    }

    private function recycleDispatch(): array
    {
        $run = $this->privateRoot . '/run/';
        $heartbeat = @filemtime($run . 'cron-heartbeat');
        $age = $heartbeat === false ? null : max(0, time() - $heartbeat);
        $path = $run . 'storage-recycle-dispatch.json';
        $raw = !is_link($path) && is_file($path) ? @file_get_contents($path, false, null, 0, 1025) : false;
        $data = is_string($raw) && strlen($raw) <= 1024 ? json_decode($raw, true) : null;
        $states = ['WORKER_MISSING', 'RUNTIME_UNAVAILABLE', 'RUNNING', 'DISPATCHED', 'WORKER_ERROR', 'BINARY_MISMATCH'];
        $valid = is_array($data) && ($data['protocol'] ?? null) === 2
            && in_array($data['state'] ?? '', $states, true)
            && is_string($data['checked_at'] ?? null) && strtotime($data['checked_at']) !== false;
        return ['heartbeat_age_seconds' => $age, 'state' => $valid ? $data['state'] : 'NOT_OBSERVED',
            'checked_at' => $valid ? $data['checked_at'] : null];
    }

    private function manualPending(?array $previous): bool
    {
        if (!in_array($previous['state'] ?? '', ['QUEUED', 'RUNNING', 'WAITING_FOR_WRITERS', 'WAITING_FOR_STOP'], true)) return false;
        // A bulk request can wait for the next stopped maintenance window.
        $ttl = ($previous['scope'] ?? '') === 'recycle' ? 86400 : 1800;
        return time() - (int) strtotime((string) ($previous['requested_at'] ?? '')) <= $ttl;
    }

    public function queueManualRemove(string $symbol, string $date, bool $coreStopped, string $scope = 'candles'): array
    {
        $this->validate($symbol, $date);
        if (!in_array($scope, ['candles', 'raw', 'options'], true)) throw new RuntimeException('Invalid removal dataset.');
        if (!($this->manualActionsEnabled ?? $this->actionsEnabled)) throw new RuntimeException('Manual removal disabled by host storage safety gate.');
        if (!$coreStopped && $scope === 'candles' && $date >= gmdate('Y-m-d', time() - 29 * 86400)) {
            throw new RuntimeException('Candles inside the retained 30-day window require stopped maintenance. Expired dates can be removed online.');
        }
        if (!$this->manualOldEnough($date)) throw new RuntimeException('Manual removal requires history older than 10 UTC days.');
        return $this->locked(function () use ($symbol, $date, $scope): array {
            if ($scope === 'candles' && $this->permanentHistory()) throw new RuntimeException('Permanent market history blocks candle removal.');
            $previous = $this->manualReport();
            if ($this->manualPending($previous)) {
                throw new RuntimeException('A removal request is already pending.');
            }
            $pins = $this->readPins();
            if ($scope === 'candles' && isset($pins[$symbol . '|' . $date])) throw new RuntimeException('Day is marked Keep.');
            if ($scope !== 'candles') {
                foreach (array_keys($pins) as $pin) {
                    if (str_ends_with($pin, '|' . $date)) throw new RuntimeException('A symbol on this date is marked Keep.');
                }
            }
            if ($scope === 'candles') {
            if ($this->dayFiles($this->quarantineRoot(), $symbol, $date)) throw new RuntimeException('Resolve quarantined files first.');
            $files = array_values(array_filter($this->dayFiles($this->activeRoot(), $symbol, $date), function (string $path): bool {
                $parts = explode('/', substr($path, strlen($this->activeRoot()) + 1));
                return in_array($parts[1] ?? '', self::MANUAL_FRAMES, true);
            }));
            if (!$files || count($files) > self::MAX_FILES_PER_ACTION) throw new RuntimeException('No eligible intraday files.');
            foreach ($files as $path) {
                $info = lstat($path);
                if ($info === false || $info['nlink'] !== 1 || time() - $info['mtime'] < 86400) {
                    throw new RuntimeException('History is linked or recently modified.');
                }
            }
            } else {
                $symbol = $scope;
                $files = []; // Worker resolves only known provider/interval date partitions.
            }
            $request = ['schema' => 'QNEXT.STORAGE.MANUAL_REMOVE/1', 'state' => 'QUEUED',
                'scope' => $scope, 'symbol' => $symbol, 'date' => $date, 'requested_at' => gmdate('c')];
            $this->audit('manual-remove-request', $symbol, $date, count($files));
            AtomicFile::writeJson($this->privateRoot . '/run/storage-manual-remove.json', $request, 0640);
            return $request + ['ok' => true];
        });
    }

    public function quarantine(string $symbol, string $date, bool $coreStopped): array
    {
        $this->validate($symbol, $date);
        if (!$this->actionsEnabled) throw new RuntimeException('Storage quarantine is disabled until staging verification.');
        if (!$coreStopped) throw new RuntimeException('Market Core must be confirmed stopped before historical data removal.');
        if (!$this->oldEnough($date)) throw new RuntimeException('Recent history is protected for at least 35 days.');
        return $this->locked(function () use ($symbol, $date): array {
            if ($this->permanentHistory()) throw new RuntimeException('Permanent market history blocks day quarantine.');
            $pins = $this->readPins();
            if (isset($pins[$symbol . '|' . $date])) {
                throw new RuntimeException('This symbol/day is marked Keep. Unpin it first.');
            }
            $files = $this->dayFiles($this->activeRoot(), $symbol, $date);
            if ($files === [] || count($files) > self::MAX_FILES_PER_ACTION) {
                throw new RuntimeException('No eligible day files, or too many timeframes for a safe action.');
            }
            foreach ($files as $path) {
                $relative = substr($path, strlen($this->activeRoot()) + 1);
                $parts = explode('/', $relative);
                if (in_array($parts[1] ?? '', self::CORE_TIMEFRAMES, true)) {
                    throw new RuntimeException('Core 1s, 5s and 1m candles are protected from day removal.');
                }
            }
            if ($this->dayFiles($this->quarantineRoot(), $symbol, $date) !== []) {
                throw new RuntimeException('Quarantine already has this symbol/day; refusing to overwrite.');
            }
            foreach ($files as $path) {
                if (time() - (int) filemtime($path) < 48 * 3600) {
                    throw new RuntimeException('Recently modified history cannot be removed. Wait at least 48 hours after its last write.');
                }
            }
            $moved = [];
            try {
                foreach ($files as $path) {
                    $relative = substr($path, strlen($this->activeRoot()) + 1);
                    $destination = $this->quarantineRoot() . '/' . $relative;
                    $dir = dirname($destination);
                    if (!$this->safeParent($this->quarantineRoot(), $dir)) {
                        throw new RuntimeException('Quarantine destination is unsafe or unwritable.');
                    }
                    if (file_exists($destination) || is_link($destination) || !@rename($path, $destination)) {
                        throw new RuntimeException('Could not quarantine a historical file.');
                    }
                    $moved[] = [$path, $destination];
                }
                $this->audit('quarantine', $symbol, $date, count($moved));
            } catch (Throwable $error) {
                foreach (array_reverse($moved) as [$original, $destination]) {
                    @rename($destination, $original);
                }
                throw new RuntimeException('Quarantine failed; moved files were rolled back where possible.', 0, $error);
            }
            return ['ok' => true, 'state' => 'quarantined', 'files' => count($moved)];
        });
    }

    public function restore(string $symbol, string $date, bool $coreStopped): array
    {
        $this->validate($symbol, $date);
        if (!$this->actionsEnabled) throw new RuntimeException('Storage restore is disabled until staging verification.');
        if (!$coreStopped) throw new RuntimeException('Market Core must be confirmed stopped before restore.');
        return $this->locked(function () use ($symbol, $date): array {
            $files = $this->dayFiles($this->quarantineRoot(), $symbol, $date);
            if ($files === [] || count($files) > self::MAX_FILES_PER_ACTION) {
                throw new RuntimeException('No quarantined files found or too many timeframes.');
            }
            if ($this->dayFiles($this->activeRoot(), $symbol, $date) !== []) {
                throw new RuntimeException('Active history already contains files for this day; no overwrite permitted.');
            }
            $moved = [];
            try {
                foreach ($files as $path) {
                    $relative = substr($path, strlen($this->quarantineRoot()) + 1);
                    $destination = $this->activeRoot() . '/' . $relative;
                    if (!$this->safeParent($this->activeRoot(), dirname($destination))) {
                        throw new RuntimeException('Active storage destination is unsafe or unwritable.');
                    }
                    if (file_exists($destination) || is_link($destination) || !@rename($path, $destination)) {
                        throw new RuntimeException('Could not restore historical file.');
                    }
                    $moved[] = [$path, $destination];
                }
                $this->audit('restore', $symbol, $date, count($moved));
            } catch (Throwable $error) {
                foreach (array_reverse($moved) as [$original, $destination]) {
                    @rename($destination, $original);
                }
                throw new RuntimeException('Restore failed; moved files were rolled back where possible.', 0, $error);
            }
            return ['ok' => true, 'state' => 'active', 'files' => count($moved)];
        });
    }

    private function dayFiles(string $root, string $symbol, string $date): array
    {
        $base = $root . '/' . $symbol;
        if (is_link($root) || is_link(dirname($root)) || !is_dir($base) || is_link($base)) return [];
        $files = [];
        foreach ($this->children($base) as $tf) {
            if (!self::validPart($tf) || is_link($base . '/' . $tf) || !is_dir($base . '/' . $tf)) continue;
            $year = substr($date, 0, 4);
            $month = substr($date, 5, 2);
            $dir = $base . '/' . $tf . '/' . $year . '/' . $month;
            if (is_link($base . '/' . $tf . '/' . $year) || is_link($dir) || !is_dir($dir)) continue;
            foreach (['.jsonl', '.jsonl.gz', '.jsonl.ref'] as $extension) {
                $path = $dir . '/' . $date . $extension;
                if (is_link($path)) throw new RuntimeException('Linked history file is not eligible.');
                if (is_file($path)) $files[] = $path;
            }
            if (count($files) > self::MAX_FILES_PER_ACTION) break;
        }
        return $files;
    }

    private function symbols(): array
    {
        $seen = [];
        foreach ([$this->activeRoot(), $this->quarantineRoot()] as $root) {
            if (!is_dir($root) || is_link($root)) continue;
            foreach ($this->children($root) as $entry) {
                if (self::validSymbol($entry) && !is_link($root . '/' . $entry) && is_dir($root . '/' . $entry)) {
                    $seen[$entry] = true;
                }
            }
        }
        $all = array_keys($seen);
        sort($all);
        return array_slice($all, 0, 250);
    }

    private function children(string $directory): array
    {
        if (!is_dir($directory) || is_link($directory) || !is_readable($directory)) return [];
        $items = [];
        try {
            foreach (new FilesystemIterator($directory, FilesystemIterator::SKIP_DOTS) as $entry) {
                if (count($items) >= self::MAX_SCAN_ENTRIES) break;
                $items[] = $entry->getFilename();
            }
        } catch (Throwable) {
            return [];
        }
        return $items;
    }

    private function safeParent(string $root, string $dir): bool
    {
        if (is_link($root) || is_link(dirname($root))) return false;
        if (!is_dir($root) && !@mkdir($root, 0750, true) && !is_dir($root)) return false;
        $relative = ltrim(substr($dir, strlen($root)), '/');
        $current = $root;
        foreach (explode('/', $relative) as $part) {
            if (!self::validPart($part)) return false;
            $current .= '/' . $part;
            if (is_link($current)) return false;
            if (!is_dir($current) && !@mkdir($current, 0750) && !is_dir($current)) return false;
        }
        return true;
    }

    private function locked(callable $fn): array
    {
        $dir = $this->privateRoot . '/run';
        if (!is_dir($dir) && !@mkdir($dir, 0750, true) && !is_dir($dir)) {
            throw new RuntimeException('Cannot create storage operation lock directory');
        }
        $file = fopen($dir . '/storage-days.lock', 'c');
        if ($file === false) throw new RuntimeException('Cannot open storage operation lock');
        try {
            if (!flock($file, LOCK_EX)) throw new RuntimeException('Cannot acquire storage operation lock');
            return $fn();
        } finally {
            flock($file, LOCK_UN);
            fclose($file);
        }
    }

    private function readPins(): array
    {
        $path = $this->pinsPath();
        if (!is_file($path)) return [];
        $payload = json_decode((string) file_get_contents($path), true);
        if (!is_array($payload) || ($payload['schema'] ?? null) !== self::SCHEMA || !is_array($payload['kept'] ?? null)) {
            throw new RuntimeException('Invalid storage kept-days manifest');
        }
        $pins = [];
        foreach ($payload['kept'] as $entry) {
            if (is_array($entry) && self::validSymbol((string) ($entry['symbol'] ?? '')) &&
                self::validDate((string) ($entry['date'] ?? ''))) {
                $pins[$entry['symbol'] . '|' . $entry['date']] = true;
            }
        }
        return $pins;
    }

    private function validate(string $symbol, string $date): void
    {
        if (!self::validSymbol($symbol) || !self::validDate($date)) {
            throw new RuntimeException('Invalid storage symbol or date');
        }
    }

    private function oldEnough(string $date): bool
    {
        $cutoff = (new \DateTimeImmutable('today', new \DateTimeZone('Asia/Kolkata')))
            ->modify('-' . self::MIN_AGE_DAYS . ' days')->format('Y-m-d');
        return $date < $cutoff;
    }

    private function withinBudget(float $started, int $entries): bool
    {
        return $entries < self::MAX_SCAN_ENTRIES && microtime(true) - $started < self::SCAN_BUDGET_SECONDS;
    }

    private static function validPart(string $part): bool
    {
        return $part !== '.' && $part !== '..' && preg_match('/^[A-Za-z0-9_.+-]{1,80}$/D', $part) === 1;
    }

    private static function validSymbol(string $symbol): bool
    {
        return self::validPart($symbol);
    }

    private static function validDate(string $date): bool
    {
        return preg_match('/^(\d{4})-(\d{2})-(\d{2})$/D', $date, $match) === 1 &&
            checkdate((int) $match[2], (int) $match[3], (int) $match[1]);
    }

    private function activeRoot(): string { return $this->privateRoot . '/storage/market'; }
    private function quarantineRoot(): string { return $this->privateRoot . '/storage-quarantine/market'; }
    private function pinsPath(): string { return $this->privateRoot . '/config/storage-kept-days.json'; }

    private function audit(string $action, string $symbol, string $date, int $files): void
    {
        $path = $this->privateRoot . '/run/storage-days-actions.jsonl';
        $record = json_encode(['at' => gmdate('c'), 'action' => $action, 'symbol' => $symbol, 'date' => $date, 'files' => $files], JSON_THROW_ON_ERROR);
        if (@file_put_contents($path, $record . "\n", FILE_APPEND | LOCK_EX) === false) {
            throw new RuntimeException('Could not write storage action audit');
        }
    }
}
