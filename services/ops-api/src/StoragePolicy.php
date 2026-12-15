<?php

declare(strict_types=1);

namespace QNext\Ops;

use RuntimeException;

final class StoragePolicy
{
    public function __construct(private readonly string $root) {}

    public static function defaults(): array
    {
        return [
            'schema' => 'QNEXT.STORAGE.POLICY/1',
            'raw_days' => null,
            'online_recycle_daily' => false,
            'canonical_dependency_from_utc' => 'inherit',
            'raw_capture' => 'inherit',
            'option_sampling' => 'inherit',
            'archive_enabled' => false,
            'archive_after_days' => 7,
            'research_auto_retire' => false,
            'chart_cleanup' => 'off',
            'chart_cleanup_run' => '',
            'log_rotation_enabled' => true,
            'log_expiry_enabled' => false,
            'log_keep_days' => 30,
            'quant_quarantine_days' => null,
            'lab_quarantine_days' => null,
            'warning_percent' => 80,
            'critical_percent' => 90,
        ];
    }

    public static function validate(array $data): array
    {
        $defaults = self::defaults();
        if (array_diff_key($data, $defaults)) {
            throw new RuntimeException('unknown storage policy field');
        }
        $value = array_replace($defaults, $data);
        if ($value['schema'] !== $defaults['schema']
            || !in_array($value['raw_days'], [null, 0, 7, 15, 30, 90], true)
            || !in_array($value['raw_capture'], ['inherit', 'off', 'on'], true)
            || !in_array($value['option_sampling'], ['inherit', '1s+15s', '15s', 'off'], true)
            || !self::validDependencyCutover($value['canonical_dependency_from_utc'])
            || !is_bool($value['online_recycle_daily'])
            || !is_bool($value['archive_enabled'])
            || !is_bool($value['research_auto_retire'])
            || !in_array($value['chart_cleanup'], ['off', 'verify', 'local', 'external'], true)
            || !is_string($value['chart_cleanup_run'])
            || ($value['chart_cleanup'] !== 'off' && (!preg_match('/^[0-9]{13,16}$/D', $value['chart_cleanup_run']) || $value['research_auto_retire'] || $value['option_sampling'] !== 'off' || $value['raw_capture'] !== 'off'))
            || !in_array($value['archive_after_days'], [7, 15, 30, 90], true)
            || !is_bool($value['log_rotation_enabled'])
            || !is_bool($value['log_expiry_enabled'])
            || !in_array($value['log_keep_days'], [7, 15, 30, 90], true)
            || !in_array($value['quant_quarantine_days'], [null, 30, 90], true)
            || !in_array($value['lab_quarantine_days'], [null, 30, 90], true)
            || !is_int($value['warning_percent']) || !is_int($value['critical_percent'])
            || $value['warning_percent'] < 50 || $value['critical_percent'] > 99
            || $value['warning_percent'] >= $value['critical_percent']) {
            throw new RuntimeException('invalid storage policy');
        }
        return $value;
    }

    private static function validDependencyCutover(mixed $value): bool
    {
        if (in_array($value, ['inherit', 'off'], true)) return true;
        return is_string($value) && preg_match('/^(\d{4})-(\d{2})-(\d{2})$/D', $value, $parts) === 1
            && checkdate((int) $parts[2], (int) $parts[3], (int) $parts[1]);
    }

    private function permanentMarkerVerified(): bool
    {
        $marker = $this->root . '/config/canonical-candles-permanent';
        return !is_link(dirname($marker)) && !is_link($marker) && is_file($marker)
            && trim((string) @file_get_contents($marker, false, null, 0, 129)) === 'PERMANENT CANONICAL HISTORY/1';
    }

    public function read(): array
    {
        $path = $this->root . '/config/storage-policy.json';
        if (is_link(dirname($path)) || is_link($path)) {
            throw new RuntimeException('unsafe storage policy path');
        }
        if (!file_exists($path)) return self::defaults();
        $raw = file_get_contents($path, false, null, 0, 8193);
        if ($raw === false || strlen($raw) > 8192) {
            throw new RuntimeException('storage policy unreadable');
        }
        $data = json_decode($raw, true);
        if (!is_array($data)) throw new RuntimeException('invalid storage policy JSON');
        return self::validate($data);
    }

    public static function version(array $policy): string
    {
        return hash('sha256', json_encode($policy, JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR));
    }

    public function snapshot(): array
    {
        $policy = $this->read();
        return ['policy' => $policy, 'version' => self::version($policy)];
    }

    public function save(array $data, bool $actionsEnabled, bool $manualActionsEnabled = false): array
    {
        return AtomicFile::withLock($this->root . '/config/storage-policy.json', function () use ($data, $actionsEnabled, $manualActionsEnabled): array {
            return $this->saveUnlocked($data, $actionsEnabled, $manualActionsEnabled);
        });
    }

    private function saveUnlocked(array $data, bool $actionsEnabled, bool $manualActionsEnabled): array
    {
        if (array_key_exists('expected_version', $data)) {
            $version = $data['expected_version'];
            if (!is_string($version) || !hash_equals(self::version($this->read()), $version)) {
                throw new RuntimeException('Storage policy changed; reload before saving');
            }
            unset($data['expected_version']);
        }
        $confirm = $data['confirm'] ?? null;
        unset($data['confirm']);
        $previous = $this->read();
        $data['canonical_dependency_from_utc'] ??= $previous['canonical_dependency_from_utc'];
        $value = self::validate($data);
        if ($confirm !== 'APPLY STORAGE POLICY') {
            throw new RuntimeException('explicit storage policy confirmation required');
        }
        if (($value['raw_days'] !== null || $value['log_expiry_enabled'] || $value['research_auto_retire']
            || in_array($value['chart_cleanup'], ['local', 'external'], true)
            || $value['quant_quarantine_days'] !== null || $value['lab_quarantine_days'] !== null)
            && !$actionsEnabled) {
            throw new RuntimeException('retention changes require enabled storage actions and explicit confirmation');
        }
        if ($value['online_recycle_daily'] && !$manualActionsEnabled) {
            throw new RuntimeException('Daily recycle requires enabled manual storage actions and explicit confirmation.');
        }
        $cutover = $value['canonical_dependency_from_utc'];
        if (!in_array($cutover, ['inherit', 'off'], true) && $cutover !== $previous['canonical_dependency_from_utc']
            && (!$actionsEnabled || !$this->permanentMarkerVerified())) {
            throw new RuntimeException('Canonical activation requires enabled storage actions and verified permanent history protection.');
        }
        if (!in_array($cutover, ['inherit', 'off'], true) && $value['online_recycle_daily']) {
            throw new RuntimeException('Disable daily recycle before canonical activation.');
        }
        if (in_array($value['chart_cleanup'], ['local', 'external'], true)) {
            $report = $this->readStatus('chart-cleanup.json');
            if (($report['state'] ?? '') !== 'COMPLETE' || ($report['held'] ?? 0) !== 0 || ($report['mode'] ?? '') !== 'verify' || ($report['run'] ?? '') !== $value['chart_cleanup_run'] || ($report['verified'] ?? 0) < 1) {
                // Saving unrelated settings while a confirmed job is active is allowed.
                $previous = $this->read();
                if ($previous['chart_cleanup'] !== $value['chart_cleanup'] || $previous['chart_cleanup_run'] !== $value['chart_cleanup_run']) {
                    throw new RuntimeException('Finish candle verification before cleaning research.');
                }
            }
            if ($value['chart_cleanup'] === 'external' && !$this->researchBackupReady()) {
                throw new RuntimeException('Separate research backup unavailable.');
            }
        }
        AtomicFile::writeJson($this->root . '/config/storage-policy.json', $value);
        return $value;
    }

    public function status(): array
    {
        $result = $this->readStatus('storage-maintenance.json');
        $result['intelligence_retention'] = $this->readStatus('intelligence-retention.json');
        $result['research_retirement'] = $this->readStatus('research-retirement.json');
        $result['research_backup_ready'] = $this->researchBackupReady();
        $marker = $this->root . '/config/research-post-close-certified';
        $result['research_post_close_certified'] = !is_link(dirname($marker)) && !is_link($marker) && is_file($marker)
            && trim((string) @file_get_contents($marker, false, null, 0, 256)) === 'OPTION RECORDING OFF; CLOSED OPTION READERS AND WRITERS VERIFIED';
        $result['candle_compression'] = $this->readStatus('candle-compression.json');
        $result['candle_retirement'] = $this->readStatus('candle-retirement.json');
        $result['candle_backup_ready'] = $this->separateBackupReady('candle-backup-root');
        $retireMarker = $this->root . '/config/candle-retirement-enabled';
        $result['candle_retirement_certified'] = !is_link(dirname($retireMarker)) && !is_link($retireMarker) && is_file($retireMarker)
            && trim((string) @file_get_contents($retireMarker, false, null, 0, 128)) === 'CANDLE RETIREMENT READERS BACKUP AND ROLLBACK VERIFIED';
        $expiry = $this->root . '/config/candle-expiry-30d-enabled';
        $result['candle_expiry_configured'] = !is_link(dirname($expiry)) && !is_link($expiry) && is_file($expiry)
            && trim((string) @file_get_contents($expiry, false, null, 0, 128)) === '30 DAY INTRADAY EXPIRY AND ALL WRITERS VERIFIED';
        $permanent = $this->root . '/config/canonical-candles-permanent';
        $result['permanent_market_history'] = is_link(dirname($permanent)) || is_link($permanent) || file_exists($permanent);
        $result['canonical_activation_ready'] = $this->permanentMarkerVerified();
        $result['candle_expiry_effective'] = $result['candle_expiry_configured'] && !$result['permanent_market_history'];
        $result['chart_cleanup'] = $this->readStatus('chart-cleanup.json');
        return $result;
    }

    // Read-only prerequisite check; never authorizes deletion. The worker
    // independently verifies the backup device, each checksum and offline state.
    private function researchBackupReady(): bool
    {
        return $this->separateBackupReady('research-backup-root');
    }

    private function separateBackupReady(string $name): bool
    {
        $config = $this->root . '/config/' . $name;
        if (is_link(dirname($config)) || is_link($config) || !is_file($config)) return false;
        $raw = @file_get_contents($config, false, null, 0, 4097);
        if ($raw === false || strlen($raw) > 4096) return false;
        $base = trim($raw);
        if ($base === '' || $base === '/' || $base[0] !== '/' || str_contains($base, "\0")) return false;
        if (@realpath($base) !== $base || !is_dir($base)) return false;
        $local = @stat($this->root);
        $backup = @stat($base);
        return is_array($local) && is_array($backup) && $local['dev'] !== $backup['dev'];
    }

    private function readStatus(string $name): array
    {
        $path = $this->root . '/run/' . $name;
        if (is_link($path) || !is_file($path)) return ['state' => 'NOT_RUN'];
        $raw = @file_get_contents($path, false, null, 0, 65537);
        if ($raw === false || strlen($raw) > 65536) return ['state' => 'UNAVAILABLE'];
        $value = json_decode($raw, true);
        return is_array($value) ? $value : ['state' => 'UNAVAILABLE'];
    }
}
