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
            return ['version' => 'builtin-dec07-2026', 'rules' => []];
        }
        $contents = file_get_contents($this->path);
        if ($contents === false || strlen($contents) > 256 * 1024) {
            throw new RuntimeException('cannot read session policy');
        }
        $policy = json_decode($contents, true, 512, JSON_THROW_ON_ERROR);
        if (!is_array($policy) || !is_string($policy['version'] ?? null) ||
            $policy['version'] === '' || strlen($policy['version']) > 80 ||
            !is_array($policy['rules'] ?? null) || !array_is_list($policy['rules']) ||
            count($policy['rules']) < 1 || count($policy['rules']) > 256) {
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
        return $policy;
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

    // Append-only with optimistic version check and a process-shared writer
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
            if (count($policy['rules']) >= 256) {
                throw new RuntimeException('session policy rule limit reached');
            }
            $today = (new \DateTimeImmutable('now', new \DateTimeZone('Asia/Kolkata')))->format('Y-m-d');
            $last = $policy['rules'] === [] ? '2026-12-07' : $policy['rules'][count($policy['rules']) - 1]['effective_from'];
            $rule = [
                'effective_from' => $payload['effective_from'] ?? null,
                'derivative_close_minute' => $payload['derivative_close_minute'] ?? null,
                'source' => $payload['source'] ?? null,
                'index_expiry_close_minute' => $payload['index_expiry_close_minute'] ?? 0,
            ];
            self::validateRule($rule, max($today, $last));
            $policy['rules'][] = $rule;
            $policy['version'] = 'session-' . substr(hash('sha256', json_encode($policy['rules'], JSON_THROW_ON_ERROR)), 0, 24);
            AtomicFile::writeJson($this->path, $policy);
            return ['policy' => $policy, 'activation' => 'future_reload_pending'];
        } finally {
            flock($lock, LOCK_UN);
            fclose($lock);
        }
    }
}
