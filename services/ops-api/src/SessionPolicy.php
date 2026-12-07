<?php

declare(strict_types=1);

namespace QNext\Ops;

use RuntimeException;

final class SessionPolicy
{
    public function __construct(private readonly string $path)
    {
    }

    public function read(): array
    {
        if (!is_file($this->path)) {
            return ['version' => 'builtin-dec07-2026', 'rules' => [], 'calendar_years' => []];
        }
        $contents = file_get_contents($this->path);
        if ($contents === false || strlen($contents) > 256 * 1024) {
            throw new RuntimeException('cannot read session policy');
        }
        $policy = json_decode($contents, true, 512, JSON_THROW_ON_ERROR);
        if (!is_array($policy) || !is_string($policy['version'] ?? null) ||
            $policy['version'] === '' || strlen($policy['version']) > 80 ||
            !is_array($policy['rules'] ?? null) || !array_is_list($policy['rules']) ||
            count($policy['rules']) > 256) {
            throw new RuntimeException('invalid stored session policy');
        }
        $previous = '2026-12-07';
        foreach ($policy['rules'] as $rule) {
            if (!is_array($rule)) {
                throw new RuntimeException('invalid stored session rule');
            }
            self::validateRule($rule, $previous);
            $previous = $rule['effective_from'];
        }
        $policy['calendar_years'] = $policy['calendar_years'] ?? [];
        self::validateCalendarYears($policy['calendar_years']);
        return $policy;
    }

    private static function validateCalendarYears(mixed $years): void
    {
        if (!is_array($years) || !array_is_list($years) || count($years) > 40) {
            throw new RuntimeException('invalid calendar extension list');
        }
        $next = ['NSE_EQ' => 2027, 'NSE_FO' => 2027, 'BSE_EQ' => 2027, 'BSE_FO' => 2027];
        foreach ($years as $year) {
            if (!is_array($year)) {
                throw new RuntimeException('invalid calendar year');
            }
            $id = $year['calendar_id'] ?? null;
            $number = $year['year'] ?? null;
            $source = $year['source'] ?? null;
            $holidays = $year['holidays'] ?? null;
            if (!is_string($id) || !isset($next[$id]) || $number !== $next[$id] || $number > 2036 ||
                !is_string($source) || trim($source) === '' || strlen($source) > 512 ||
                !is_array($holidays) || !array_is_list($holidays) || count($holidays) < 1 || count($holidays) > 366) {
                throw new RuntimeException('calendar must extend one known segment by its next complete year with an official source');
            }
            $previous = '';
            foreach ($holidays as $holiday) {
                $date = is_array($holiday) ? ($holiday['date'] ?? null) : null;
                $name = is_array($holiday) ? ($holiday['name'] ?? null) : null;
                if (!is_string($date) || !preg_match('/^\\d{4}-\\d{2}-\\d{2}$/D', $date) ||
                    (int) substr($date, 0, 4) !== $number ||
                    !checkdate((int) substr($date, 5, 2), (int) substr($date, 8, 2), $number) ||
                    $date <= $previous || !is_string($name) || trim($name) === '' || strlen($name) > 256) {
                    throw new RuntimeException('holiday dates must be unique, ascending and within the stated year');
                }
                $previous = $date;
            }
            $next[$id]++;
        }
    }

    private static function validateRule(array $rule, string $after): void
    {
        $day = $rule['effective_from'] ?? null;
        $minute = $rule['derivative_close_minute'] ?? null;
        $source = $rule['source'] ?? null;
        $expiry = $rule['index_expiry_close_minute'] ?? 0;
        if (!is_string($day) || !preg_match('/^\d{4}-\d{2}-\d{2}$/D', $day) ||
            !checkdate((int) substr($day, 5, 2), (int) substr($day, 8, 2), (int) substr($day, 0, 4)) ||
            $day <= $after || !is_int($minute) || $minute < 30 || $minute > 59 ||
            !is_string($source) || trim($source) === '' || strlen($source) > 512 ||
            !is_int($expiry) || ($expiry !== 0 && ($expiry < 30 || $expiry > $minute))) {
            throw new RuntimeException('require a later effective date, close 15:30–15:59 and an exchange notice reference');
        }
    }

    private function writePolicy(array $previous, array $policy): array
    {
        // Version includes the previous revision to distinguish a rollback
        // from the historical revision with identical rule contents.
        $policy['version'] = 'session-' . substr(hash('sha256', json_encode([$previous['version'], $policy['rules'], $policy['calendar_years']], JSON_THROW_ON_ERROR)), 0, 24);
        // Match the Go loader's 256 KiB limit, including pretty-print overhead.
        if (strlen(json_encode($policy, JSON_THROW_ON_ERROR | JSON_PRETTY_PRINT)) > 250 * 1024) {
            throw new RuntimeException('session policy exceeds runtime size limit');
        }
        $archive = dirname($this->path) . '/session-policy-archive/' . hash('sha256', $previous['version']) . '.json';
        if (!is_file($archive)) {
            AtomicFile::writeJson($archive, $previous);
        }
        AtomicFile::writeJson($this->path, $policy);
        return $policy;
    }

    // Future-only append/rollback with optimistic version check and a process-shared writer
    // lock. Never replace an active or historical rule through the admin API.
    public function append(array $payload): array
    {
        $dir = dirname($this->path);
        if (!is_dir($dir) && !mkdir($dir, 0750, true) && !is_dir($dir)) {
            throw new RuntimeException('cannot create session policy directory');
        }
        $lock = fopen($this->path . '.lock', 'c');
        if ($lock === false) {
            throw new RuntimeException('cannot open session policy lock');
        }
        try {
            if (!flock($lock, LOCK_EX)) {
                throw new RuntimeException('cannot lock session policy');
            }
            $policy = $this->read();
            if (($payload['expected_version'] ?? null) !== $policy['version']) {
                throw new RuntimeException('session policy changed; reload before saving');
            }
            $previous = $policy;
            $today = (new \DateTimeImmutable('now', new \DateTimeZone('Asia/Kolkata')))->format('Y-m-d');
            if (array_key_exists('rollback_last', $payload)) {
                $kind = $payload['rollback_last'];
                if ($kind !== 'rule' && $kind !== 'calendar') {
                    throw new RuntimeException('invalid future rollback target');
                }
                $key = $kind === 'rule' ? 'rules' : 'calendar_years';
                $last = end($policy[$key]);
                if ($last === false) {
                    throw new RuntimeException('no future entry to roll back');
                }
                $date = $kind === 'rule' ? $last['effective_from'] : sprintf('%04d-01-01', $last['year']);
                if ($date <= $today) {
                    throw new RuntimeException('rollback cannot remove an active or historical entry');
                }
                array_pop($policy[$key]);
                $policy = $this->writePolicy($previous, $policy);
                return ['policy' => $policy, 'activation' => 'future_reload_pending'];
            }
            if (array_key_exists('calendar_year', $payload)) {
                $year = $payload['calendar_year'];
                if (!is_array($year) || !is_int($year['year'] ?? null) ||
                    sprintf('%04d-01-01', $year['year']) <= $today) {
                    throw new RuntimeException('calendar extension must start in a future year');
                }
                // Retain only schema fields to keep PHP and Go validation aligned.
                $holidays = $year['holidays'] ?? null;
                if (!is_array($holidays) || !array_is_list($holidays)) {
                    throw new RuntimeException('holiday list required');
                }
                $clean = [
                    'calendar_id' => $year['calendar_id'] ?? null,
                    'year' => $year['year'],
                    'source' => $year['source'] ?? null,
                    'holidays' => array_map(static function ($holiday) {
                        if (!is_array($holiday)) {
                            throw new RuntimeException('invalid holiday');
                        }
                        return ['date' => $holiday['date'] ?? null, 'name' => $holiday['name'] ?? null];
                    }, $holidays),
                ];
                $policy['calendar_years'][] = $clean;
                self::validateCalendarYears($policy['calendar_years']);
                $policy = $this->writePolicy($previous, $policy);
                return ['policy' => $policy, 'activation' => 'future_reload_pending'];
            }
            if (count($policy['rules']) >= 256) {
                throw new RuntimeException('session policy rule limit reached');
            }
            $last = $policy['rules'] === [] ? '2026-12-07' : $policy['rules'][count($policy['rules']) - 1]['effective_from'];
            $rule = [
                'effective_from' => $payload['effective_from'] ?? null,
                'derivative_close_minute' => $payload['derivative_close_minute'] ?? null,
                'source' => $payload['source'] ?? null,
                'index_expiry_close_minute' => $payload['index_expiry_close_minute'] ?? 0,
            ];
            self::validateRule($rule, max($today, $last));
            $policy['rules'][] = $rule;
            $policy = $this->writePolicy($previous, $policy);
            return ['policy' => $policy, 'activation' => 'future_reload_pending'];
        } finally {
            flock($lock, LOCK_UN);
            fclose($lock);
        }
    }
}
