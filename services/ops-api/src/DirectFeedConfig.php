<?php

declare(strict_types=1);

namespace QNext\Ops;

use RuntimeException;

final class DirectFeedConfig
{
    private const MAX_FEEDS = 8;
    private const BITUNIX_STAGING_KEYS = ['BTCUSDT', 'ETHUSDT'];

    public function __construct(private readonly string $path)
    {
    }

    private function validate(mixed $feeds): array
    {
        if (!is_array($feeds) || !array_is_list($feeds) || count($feeds) > self::MAX_FEEDS) {
            throw new RuntimeException('At most eight additional direct feeds are supported');
        }
        $seen = [];
        $result = [];
        foreach ($feeds as $feed) {
            if (!is_array($feed) || array_diff(array_keys($feed), ['adapter', 'instrument_id', 'provider_key', 'enabled', 'record_1s']) !== []) {
                throw new RuntimeException('Invalid direct feed fields');
            }
            $key = $feed['provider_key'] ?? null;
            $id = $feed['instrument_id'] ?? null;
            $one = $feed['record_1s'] ?? false;
            $adapter = $feed['adapter'] ?? '';
            $valid = is_string($key) && (
                ($adapter === 'okx-linear-swap' && preg_match('/^[A-Z0-9]{1,20}-[A-Z0-9]{1,20}-SWAP$/D', $key)
                    && $id === 'OKX:' . $key && $key !== 'XAU-USDT-SWAP')
                || ($adapter === 'bitunix-perpetual' && in_array($key, self::BITUNIX_STAGING_KEYS, true)
                    && $id === 'BITUNIX:' . $key));
            if (!$valid || !is_bool($feed['enabled'] ?? null) || !is_bool($one) || isset($seen[$id])) {
                throw new RuntimeException('Unsupported, duplicate or reserved direct feed');
            }
            $seen[$id] = true;
            $result[] = ['adapter' => $adapter, 'instrument_id' => $id,
                'provider_key' => $key, 'enabled' => $feed['enabled'], 'record_1s' => $one];
        }
        return $result;
    }

    // One server-owned catalog contract. A discovery failure never promotes
    // staging candidates to verified instruments or hides their limited scope.
    public static function catalog(?array $runtime): array
    {
        $rows = [];
        $seen = [];
        $available = ($runtime['adapter'] ?? null) === 'okx-linear-swap'
            && is_array($runtime['instruments'] ?? null)
            && array_is_list($runtime['instruments'])
            && count($runtime['instruments']) <= 10000;
        if ($available) {
            foreach ($runtime['instruments'] as $item) {
                $key = is_array($item) ? ($item['provider_key'] ?? null) : null;
                if (!is_string($key) || !preg_match('/^[A-Z0-9]{1,20}-[A-Z0-9]{1,20}-SWAP$/D', $key)
                    || $key === 'XAU-USDT-SWAP' || ($item['instrument_id'] ?? null) !== 'OKX:' . $key
                    || isset($seen[$key])) {
                    continue;
                }
                $seen[$key] = true;
                $rows[] = ['adapter' => 'okx-linear-swap', 'instrument_id' => 'OKX:' . $key,
                    'provider_key' => $key, 'candidate' => false];
            }
        }
        foreach (self::BITUNIX_STAGING_KEYS as $key) {
            $rows[] = ['adapter' => 'bitunix-perpetual', 'instrument_id' => 'BITUNIX:' . $key,
                'provider_key' => $key, 'candidate' => true];
        }
        return ['adapter' => 'okx-linear-swap',
            'discovered_at' => $available && is_string($runtime['discovered_at'] ?? null) ? $runtime['discovered_at'] : '',
            'discovery_status' => $available ? 'available' : 'unavailable', 'instruments' => $rows];
    }

    public function read(): array
    {
        if (is_link($this->path) || is_link(dirname($this->path))) {
            throw new RuntimeException('Unsafe direct feed configuration path');
        }
        $raw = '{"feeds":[]}';
        if (file_exists($this->path)) {
            if (!is_file($this->path) || filesize($this->path) > 65536) {
                throw new RuntimeException('Invalid direct feed configuration file');
            }
            $raw = file_get_contents($this->path);
            if ($raw === false || strlen($raw) > 65536) {
                throw new RuntimeException('Cannot read direct feed configuration');
            }
        }
        $config = json_decode($raw, true, 512, JSON_THROW_ON_ERROR);
        if (!is_array($config) || array_keys($config) !== ['feeds']) {
            throw new RuntimeException('Invalid stored direct feed configuration');
        }
        return ['version' => hash('sha256', $raw), 'max_feeds' => self::MAX_FEEDS,
            'feeds' => $this->validate($config['feeds']), 'activation' => 'restart_required'];
    }

    public function save(array $payload): array
    {
        // Never auto-restart or alter another provider's runtime settings.
        if (!is_string($payload['expected_version'] ?? null)) {
            throw new RuntimeException('Expected configuration version required');
        }
        $feeds = $this->validate($payload['feeds'] ?? null);
        $dir = dirname($this->path);
        if (!is_dir($dir) || is_link($dir) || is_link($this->path) || is_link($this->path . '.lock')) {
            throw new RuntimeException('Unsafe direct feed configuration directory');
        }
        $lock = fopen($this->path . '.lock', 'c');
        if ($lock === false) {
            throw new RuntimeException('Cannot lock direct feed configuration');
        }
        try {
            if (!flock($lock, LOCK_EX)) {
                throw new RuntimeException('Cannot lock direct feed configuration');
            }
            $before = $this->read();
            if (!hash_equals($before['version'], $payload['expected_version'])) {
                throw new RuntimeException('Configuration changed; reload before saving');
            }
            AtomicFile::writeJson($this->path, ['feeds' => $feeds]);
            return $this->read();
        } finally {
            flock($lock, LOCK_UN);
            fclose($lock);
        }
    }
}
