<?php

declare(strict_types=1);

namespace QNext\Ops;

use JsonException;
use RuntimeException;

final class OpsController
{
    private ReleaseCatalog $releases;
    private ServiceControl $service;

    public function __construct(private readonly OpsConfig $config)
    {
        $this->releases = new ReleaseCatalog(
            $config->releasesRoot(),
            $config->currentLink(),
            $config->publicManifestPath(),
        );
        $this->service = new ServiceControl(
            $config->helperPath,
            [
                'QNEXT_PRIVATE_ROOT' => $config->privateRoot,
                'QNEXT_PUBLIC_ROOT' => $config->publicRoot,
                'QNEXT_MARKET_CORE_URL' => $config->marketCoreUrl,
            ],
            $config->controlRequestPath(),
            $config->desiredStatePath(),
            $config->cronHeartbeatPath(),
        );
    }

    public function status(): array
    {
        $health = $this->probe('/health');
        $ready = $this->probe('/ready');
        $version = $this->probe('/version');
        $controlMode = $this->service->controlMode();

        $service = ['ok' => false, 'output' => ''];
        $state = 'unavailable';

        if ($health['ok']) {
            $service = ['ok' => true, 'output' => $controlMode];
            $state = 'active';
        } elseif ($controlMode === 'direct') {
            try {
                $service = $this->service->run('status');
                $state = $service['ok'] ? ($service['output'] ?: 'active') : 'unavailable';
            } catch (RuntimeException $error) {
                $service = ['ok' => false, 'output' => $error->getMessage()];
            }
        } elseif ($controlMode === 'cron') {
            $desired = $this->service->desiredState();
            $service = ['ok' => true, 'output' => 'Cloudways cron supervisor'];
            $state = $desired === 'running' ? 'starting' : 'stopped';
        } else {
            $service = [
                'ok' => false,
                'output' => 'Cloudways cron supervisor setup is required',
            ];
            $state = 'setup required';
        }

        return [
            'release' => $this->releases->snapshot(),
            'service' => [
                'ok' => (bool) ($service['ok'] ?? false),
                'state' => $state,
                'output' => $service['output'] ?? '',
                'operation' => $this->service->operation(),
                'desired_state' => $this->service->desiredState(),
            ],
            'marketCore' => [
                'health' => $health,
                'ready' => $ready,
                'version' => $version,
            ],
            'storageRoot' => $this->config->privateRoot . '/storage',
            'configPath' => $this->config->configPath(),
            'host' => [
                'processControl' => $this->service->processControlAvailable(),
                'cronControl' => $this->service->cronControlAvailable(),
                'controlMode' => $controlMode,
                'helperAvailable' => $this->service->helperAvailable(),
                'helperPath' => $this->config->helperPath,
                'cronCommand' => $this->service->cronCommand(),
                'supervisor_identity' => $this->supervisorIdentity(),
            ],
        ];
    }

    private function supervisorIdentity(): array
    {
        $path = $this->config->privateRoot . '/run/supervisor-identity.json';
        $raw = is_file($path) && !is_link($path) ? @file_get_contents($path, false, null, 0, 1025) : false;
        $data = is_string($raw) && strlen($raw) <= 1024 ? json_decode($raw, true) : null;
        $expected = $this->service->helperAvailable() ? @hash_file('sha256', $this->config->helperPath) : false;
        $observed = is_array($data) ? ($data['helper_sha256'] ?? null) : null;
        $checked = is_array($data) ? ($data['checked_at'] ?? null) : null;
        $fresh = is_string($checked) && strtotime($checked) !== false && time() - strtotime($checked) <= 150;
        $valid = is_string($observed) && preg_match('/^[a-f0-9]{64}$/D', $observed);
        return ['state' => !$valid || !$fresh || !is_string($expected) ? 'UNVERIFIED'
            : (hash_equals($expected, $observed) ? 'MATCH' : 'MISMATCH'),
            'checked_at' => $fresh ? $checked : null];
    }

    public function latestPerformanceReport(): array
    {
        return (new PerformanceReport($this->config->privateRoot . '/run/performance-baseline.json'))->latest();
    }

    public function capturePerformanceReport(): array
    {
        $report = new PerformanceReport($this->config->privateRoot . '/run/performance-baseline.json');
        return $report->capture(function (): array {
            $version = $this->probe('/version');
            $feed = $this->probe('/api/v1/feed-status');
            if (!($version['ok'] ?? false) || !($feed['ok'] ?? false)
                || !is_array($version['body'] ?? null) || !is_array($feed['body'] ?? null)) {
                throw new RuntimeException('Market Core telemetry is unavailable');
            }
            return [$version['body'], $feed['body']];
        });
    }

    public function feedStatus(): array
    {
        $probe = $this->probe('/api/v1/feed-status');
        if (!($probe['ok'] ?? false)) {
            return [
                'ok' => false,
                'status' => $probe['status'] ?? null,
                'error' => $probe['error'] ?? 'market feed status unavailable',
            ];
        }

        $body = $probe['body'] ?? null;
        return [
            'ok' => true,
            'status' => $probe['status'] ?? 200,
            'body' => is_array($body) ? $body : [],
        ];
    }


    public function historicalRepairStatus(): array
    {
        $probe = $this->probe('/api/v1/history-repair');
        if (!($probe['ok'] ?? false)) {
            return [
                'ok' => false,
                'status' => $probe['status'] ?? null,
                'error' => $probe['error'] ?? 'historical repair status unavailable',
            ];
        }

        return [
            'ok' => true,
            'status' => $probe['status'] ?? 200,
            'body' => is_array($probe['body'] ?? null) ? $probe['body'] : [],
        ];
    }

    public function runHistoricalRepair(array $payload): array
    {
        $days = $payload['days'] ?? null;
        if (!is_int($days) || !in_array($days, [3, 7, 15, 30], true)) {
            throw new RuntimeException('historical repair days must be 3, 7, 15, or 30');
        }

        $markets = $payload['markets'] ?? [];
        if (!is_array($markets)) {
            throw new RuntimeException('historical repair markets must be an array');
        }
        foreach ($markets as $market) {
            if (!is_string($market) || trim($market) === '') {
                throw new RuntimeException('historical repair market names must be strings');
            }
        }

        $intradayOnly = $payload['intraday_only'] ?? false;
        if (!is_bool($intradayOnly)) {
            throw new RuntimeException('historical repair intraday_only must be boolean');
        }
        $probe = $this->requestCore(
            '/api/v1/history-repair',
            'POST',
            [
                'days' => $days,
                'markets' => array_values($markets),
                'reason' => 'admin_manual',
                'intraday_only' => $intradayOnly,
            ],
            120.0,
        );
        if (!($probe['ok'] ?? false)) {
            $body = $probe['body'] ?? null;
            $message = is_array($body)
                ? (string) ($body['message'] ?? $body['error'] ?? 'historical repair failed')
                : (string) ($probe['error'] ?? 'historical repair failed');
            throw new RuntimeException($message);
        }

        return is_array($probe['body'] ?? null) ? $probe['body'] : [];
    }

    public function diagnostics(): array
    {
        $pid = null;
        $pidPath = $this->config->marketCorePidPath();
        if (is_file($pidPath)) {
            $rawPid = trim((string) file_get_contents($pidPath));
            if (preg_match('/^[1-9][0-9]*$/', $rawPid)) {
                $pid = (int) $rawPid;
            }
        }

        $heartbeatAt = null;
        $heartbeatAgeSeconds = null;
        $heartbeatPath = $this->config->cronHeartbeatPath();
        if (is_file($heartbeatPath)) {
            $modified = filemtime($heartbeatPath);
            if (is_int($modified)) {
                $heartbeatAt = gmdate(DATE_ATOM, $modified);
                $heartbeatAgeSeconds = max(0, time() - $modified);
            }
        }

        $binary = null;
        foreach ($this->config->marketCoreBinaryCandidates() as $candidate) {
            if (is_file($candidate)) {
                $binary = $candidate;
                break;
            }
        }

        return [
            'desiredState' => $this->service->desiredState(),
            'pid' => $pid,
            'pidAlive' => $pid !== null && is_dir('/proc/' . $pid),
            'pidPath' => $pidPath,
            'binaryPath' => $binary,
            'binaryFound' => $binary !== null,
            'logPath' => $this->config->marketCoreLogPath(),
            'logLines' => $this->tailLog($this->config->marketCoreLogPath(), 80, 65536),
            'cronHeartbeatAt' => $heartbeatAt,
            'cronHeartbeatAgeSeconds' => $heartbeatAgeSeconds,
            'controlMode' => $this->service->controlMode(),
            'helperPath' => $this->config->helperPath,
        ];
    }

    // Return only allowlisted diagnostic codes; never expose provider URLs,
    // credentials or raw collector log lines through this endpoint.
    public function synPlusDiagnostics(): array
    {
        $root = $this->config->privateRoot;
        $pidRaw = trim((string) @file_get_contents($root . '/run/data-collector.pid', false, null, 0, 32));
        $pid = preg_match('/^[1-9][0-9]{0,9}$/D', $pidRaw) ? (int) $pidRaw : null;
        $alive = $pid !== null && is_dir('/proc/' . $pid);
        $exe = $alive ? @readlink('/proc/' . $pid . '/exe') : false;
        $process = !$alive ? 'NOT_OBSERVED' : ($exe === false ? 'PID_PRESENT_UNVERIFIED'
            : (preg_match('/^qnext-data-collector(?:-[A-Za-z0-9._-]+)?(?: \(deleted\))?$/D', basename($exe))
                ? 'RUNNING' : 'PID_MISMATCH'));

        $logPath = $root . '/logs/data-collector.log';
        $events = [];
        $patterns = [
            '/SYN\+ diagnostic startup=(MISSING_BINARY|MISSING_TOKEN)\b/' => 'startup',
            '/SYN\+ diagnostic stage=(AUTHORIZING|CONNECTING|WAITING_SPOT|FETCHING_CONTRACTS|BUILDING_PLAN|SUBSCRIBING_OPTIONS|WAITING_OPTION_FRAMES|OPTION_FRAMES_RECEIVED|ATM_REPLAN|SHARED_TRANSPORT)\b/' => 'feed',
            '/SYN\+ diagnostic snapshot quality=(GOOD|DEGRADED|STALE|INVALID)\b/' => 'snapshot',
            '/SYN\+ diagnostic bridge=(DELIVERED)\b/' => 'bridge',
        ];
        $errors = [
            'UPSTOX_ACCESS_TOKEN is required' => 'MISSING_TOKEN',
            'exited during startup' => 'STARTUP_EXIT',
            'create SYN+ collector:' => 'COLLECTOR_INIT_FAILED',
            'create research storage:' => 'STORAGE_INIT_FAILED',
            'authorize Upstox research feed:' => 'AUTHORIZATION_FAILED',
            'dial Upstox research feed:' => 'CONNECTION_FAILED',
            'read Upstox research spot:' => 'SPOT_READ_FAILED',
            'build Upstox research plan:' => 'OPTION_PLAN_FAILED',
            'send Upstox research subscription:' => 'SUBSCRIPTION_FAILED',
            'read Upstox research feed:' => 'FEED_READ_FAILED',
            'decode Upstox research' => 'DECODE_FAILED',
            'store research envelope:' => 'RESEARCH_STORE_FAILED',
            'SYN+ chart persistence:' => 'CANDLE_WRITE_FAILED',
            'SYN+ live shadow publish:' => 'BRIDGE_PUBLISH_FAILED',
            'reconnecting after error:' => 'RECONNECT_ERROR',
            'qnext-data-collector starting' => 'COLLECTOR_STARTED',
        ];
        foreach ($this->tailLog($logPath, 120, 32768) as $line) {
            $event = null;
            foreach ($patterns as $pattern => $stage) {
                if (preg_match($pattern, $line, $matches)) {
                    $event = ['stage' => $stage, 'code' => $matches[1]];
                    if ($stage === 'snapshot' && preg_match('/\bvalid=(\d+) rejected=(\d+)/', $line, $counts)) {
                        $event['valid'] = (int) $counts[1];
                        $event['rejected'] = (int) $counts[2];
                    }
                    break;
                }
            }
            if ($event === null) {
                foreach ($errors as $needle => $code) {
                    if (str_contains($line, $needle)) {
                        $event = ['stage' => 'runtime', 'code' => $code];
                        break;
                    }
                }
            }
            if ($event !== null) {
                $event['logged_at'] = preg_match('/^\d{4}\/\d{2}\/\d{2} \d{2}:\d{2}:\d{2}/', $line, $time)
                    ? $time[0] : null;
                $events[] = $event;
            }
        }

        $mode = trim((string) @file_get_contents($root . '/run/shared-upstox.mode', false, null, 0, 8));
        $modified = @filemtime($logPath);
        return [
            'process' => $process,
            'transport_mode_marker' => $mode === '1' ? 'SHARED' : ($mode === '0' ? 'LEGACY' : 'UNKNOWN'),
            'pid' => $pid,
            'log_readable' => is_readable($logPath),
            'log_age_seconds' => is_int($modified) ? max(0, time() - $modified) : null,
            'events' => array_slice($events, -20),
        ];
    }

    public function getConfig(): array
    {
        return AtomicFile::withLock($this->config->configPath(), fn (): array => $this->readConfigUnlocked());
    }

    private function readConfigUnlocked(): array
    {
        $path = $this->config->configPath();
        if (!is_file($path)) {
            $this->seedDefaultConfig($path);
        }
        if (!is_file($path)) {
            return [];
        }

        $contents = file_get_contents($path);
        if ($contents === false) {
            throw new RuntimeException('cannot read market configuration');
        }

        try {
            $decoded = json_decode($contents, true, 512, JSON_THROW_ON_ERROR);
        } catch (JsonException $error) {
            throw new RuntimeException('stored market configuration is invalid JSON', 0, $error);
        }

        if (!is_array($decoded)) {
            throw new RuntimeException('stored market configuration must be an object');
        }

        if ($decoded === []) {
            $this->seedDefaultConfig($path);
            $contents = file_get_contents($path);
            if ($contents === false) {
                throw new RuntimeException('cannot read seeded market configuration');
            }
            try {
                $decoded = json_decode($contents, true, 512, JSON_THROW_ON_ERROR);
            } catch (JsonException $error) {
                throw new RuntimeException('seeded market configuration is invalid JSON', 0, $error);
            }
            if (!is_array($decoded)) {
                throw new RuntimeException('seeded market configuration must be an object');
            }
        }

        return $decoded;
    }

    private function managedDirectFeeds(): DirectFeedConfig
    {
        $path = dirname($this->config->configPath()) . '/qnext-direct-feeds.json';
        $runtime = $this->feedStatus();
        $state = $runtime['body']['direct_feeds'] ?? [];
        if (($runtime['ok'] ?? false) !== true || ($state['config_source'] ?? '') !== 'admin'
            || ($state['config_path_id'] ?? '') !== hash('sha256', $path)) {
            throw new RuntimeException('Direct feed configuration is not managed by this admin runtime');
        }
        return new DirectFeedConfig($path);
    }

    public function instrumentSearch(string $exchange, string $query, int $page): array
    {
        $query = trim($query);
        if (!in_array($exchange, ['NSE','BSE'], true) || strlen($query) < 2 || strlen($query) > 50 || $page < 1 || $page > 10000) {
            throw new RuntimeException('Invalid instrument search');
        }
        $probe = $this->requestCore('/api/v1/instrument-search?' . http_build_query([
            'exchange' => $exchange, 'q' => $query, 'page' => $page,
        ], '', '&', PHP_QUERY_RFC3986), 'GET', null, 9.0);
        if (!($probe['ok'] ?? false) || !is_array($probe['body'] ?? null)) {
            throw new RuntimeException('Instrument discovery unavailable or rate limited');
        }
        return $probe['body'];
    }

    public function directFeedCatalog(): array
    {
        $probe = $this->requestCore('/api/v1/direct-catalog', 'GET', null, 10.0);
        if (!($probe['ok'] ?? false) || !is_array($probe['body'] ?? null)) {
            throw new RuntimeException('OKX discovery unavailable');
        }
        return $probe['body'];
    }

    public function directFeedConfig(): array
    {
        return $this->managedDirectFeeds()->read();
    }

    public function saveDirectFeedConfig(array $payload): array
    {
        return $this->managedDirectFeeds()->save($payload);
    }

    private function minuteWatchlistSnapshot(array $config): array
    {
        return ['version' => $this->configVersion($config), 'enabled' => $config['nse_1m_enabled'] ?? null,
            'symbols' => $config['nse_1m_symbols'] ?? [], 'max_symbols' => 12, 'activation' => 'restart_required'];
    }

    public function minuteWatchlist(): array
    {
        return $this->minuteWatchlistSnapshot($this->getConfig());
    }

    public function saveMinuteWatchlist(array $payload): array
    {
        return AtomicFile::withLock($this->config->configPath(), function () use ($payload): array {
            $config = $this->readConfigUnlocked();
            if (!is_string($payload['expected_version'] ?? null)
                || !hash_equals($this->configVersion($config), $payload['expected_version'])) {
                throw new RuntimeException('Market configuration changed; reload before saving');
            }
            $symbols = $payload['symbols'] ?? null;
            if (!is_bool($payload['enabled'] ?? null) || !is_array($symbols) || !array_is_list($symbols) || count($symbols) > 12) {
                throw new RuntimeException('Minute watchlist requires an enable setting and at most 12 symbols');
            }
            // Mirror Market Core validation, including the legacy core defaults.
            $ids = []; $keys = [];
            if (!empty($config['markets']) && is_array($config['markets'])) {
                foreach ($config['markets'] as $market) {
                    $ids[strtoupper((string) ($market['underlying']['instrument_id'] ?? ''))] = true;
                    $keys[(string) ($market['underlying']['provider_key'] ?? '')] = true;
                }
            } else {
                foreach (['BANKNIFTY' => 'Nifty Bank', 'MIDCPNIFTY' => 'NIFTY MID SELECT', 'FINNIFTY' => 'Nifty Fin Service'] as $ticker => $name) {
                    $ids['NSE:' . $ticker] = true; $keys['NSE_INDEX|' . $name] = true;
                }
                $ids[strtoupper((string) ($config['nifty']['instrument_id'] ?? 'NSE:NIFTY50'))] = true;
                $keys[(string) ($config['nifty']['provider_key'] ?? 'NSE_INDEX|Nifty 50')] = true;
                $ids['BSE:SENSEX'] = $ids['BSE:BANKEX'] = true;
                $keys['BSE_INDEX|SENSEX'] = $keys['BSE_INDEX|BANKEX'] = true;
            }
            $validated = [];
            foreach ($symbols as $row) {
                if (!is_array($row) || !is_string($row['symbol'] ?? null) || !is_string($row['name'] ?? null)
                    || !is_string($row['provider_key'] ?? null)
                    || (array_key_exists('disabled', $row) && !is_bool($row['disabled']))) throw new RuntimeException('Invalid minute symbol');
                $symbol = strtoupper(trim($row['symbol']));
                $name = trim($row['name']);
                $key = trim($row['provider_key']);
                $id = (str_starts_with($key, 'BSE_') ? 'BSE:' : 'NSE:') . $symbol;
                if (!preg_match('/^[A-Z0-9_.&-]{1,32}$/D', $symbol) || $name === '' || strlen($name) > 120
                    || !preg_match('/^(?:NSE|BSE)_(?:EQ|INDEX)\\|[^\\r\\n\\x00]{1,128}$/D', $key)
                    || trim(explode('|', $key, 2)[1]) === '' || isset($ids[$id]) || isset($keys[$key])) {
                    throw new RuntimeException('Invalid, duplicate or core minute-watchlist instrument');
                }
                $ids[$id] = $keys[$key] = true;
                $validated[] = ['symbol' => $symbol, 'name' => $name, 'provider_key' => $key]
                    + (!empty($row['disabled']) ? ['disabled' => true] : []);
            }
            $config['nse_1m_symbols'] = $validated;
            $config['nse_1m_enabled'] = $payload['enabled'];
            AtomicFile::writeJson($this->config->configPath(), $config);
            return $this->minuteWatchlistSnapshot($config);
        });
    }

    public function marketActivation(): array
    {
        $available = ['NIFTY', 'BANKNIFTY', 'MIDCPNIFTY', 'FINNIFTY', 'SENSEX', 'BANKEX'];
        $config = $this->getConfig();
        $configured = $config['active_markets'] ?? null;

        $active = $available;
        if (is_array($configured) && $configured !== []) {
            $active = [];
            foreach ($configured as $symbol) {
                if (!is_string($symbol)) {
                    continue;
                }
                $normalized = strtoupper(trim($symbol));
                if (in_array($normalized, $available, true) && !in_array($normalized, $active, true)) {
                    $active[] = $normalized;
                }
            }
            if ($active === []) {
                $active = $available;
            }
        }

        return [
            'version' => $this->configVersion($config),
            'available' => $available,
            'active' => $active,
        ];
    }

    private function recordingIDs(array $config): array
    {
        $ids = [];
        $markets = $config['markets'] ?? [];
        if (is_array($markets) && $markets !== []) {
            foreach ($markets as $market) {
                foreach (['underlying', 'synthetic'] as $kind) {
                    $id = $market[$kind]['instrument_id'] ?? null;
                    if (is_string($id) && $id !== '') $ids[] = $id;
                }
            }
        } else {
            $ids = [$config['nifty']['instrument_id'] ?? 'NSE:NIFTY50',
                $config['synthetic']['instrument_id'] ?? 'QNEXT:NIFTY-SYN',
                'NSE:BANKNIFTY', 'QNEXT:BANKNIFTY-SYN', 'NSE:MIDCPNIFTY', 'QNEXT:MIDCPNIFTY-SYN',
                'NSE:FINNIFTY', 'QNEXT:FINNIFTY-SYN', 'BSE:SENSEX', 'QNEXT:SENSEX-SYN',
                'BSE:BANKEX', 'QNEXT:BANKEX-SYN'];
        }
        $ids[] = 'QNEXT:NIFTY-SYN+';
        return array_values(array_unique($ids));
    }

    public function candleTimeframes(): array
    {
        $available = $this->availableTimeframes();
        $defaults = $this->defaultTimeframes();
        $config = $this->getConfig();
        $configured = $config['timeframes'] ?? null;

        $enabled = $defaults;
        if (is_array($configured) && $configured !== []) {
            $enabled = $this->orderedSubset($available, $configured);
        }
        $enabled = $this->orderedSubset($available, array_values(array_unique(array_merge($enabled, ['5s', '1m']))));

        return [
            'version' => $this->configVersion($config),
            'available' => $available,
            'enabled' => $enabled,
            'protected' => ['5s', '1m'],
            'defaults' => $defaults,
            'recording_ids' => $this->recordingIDs($config),
            'one_second_disabled' => $config['one_second_disabled'] ?? [],
        ];
    }

    public function saveCandleTimeframes(array $payload): array
    {
        return AtomicFile::withLock($this->config->configPath(), function () use ($payload): array {
            $available = $this->availableTimeframes();
            $requested = $payload['enabled'] ?? null;
            if (!is_array($requested)) {
                throw new RuntimeException('enabled candle timeframes must be an array');
            }

            foreach ($requested as $timeframe) {
                if (!is_string($timeframe) || !in_array($timeframe, $available, true)) {
                    throw new RuntimeException('unknown candle timeframe');
                }
            }
            if (!in_array('1m', $requested, true)) {
                throw new RuntimeException('1m is protected and must remain enabled');
            }

            // Canonical 5s is a locked-on formation source.
            $enabled = $this->orderedSubset($available, array_values(array_unique(array_merge($requested, ['5s']))));
            $config = $this->readConfigUnlocked();
            if (array_key_exists('expected_version', $payload) && (!is_string($payload['expected_version'])
                || !hash_equals($this->configVersion($config), $payload['expected_version']))) {
                throw new RuntimeException('Market configuration changed; reload before saving');
            }
            $config['timeframes'] = $enabled;
            if (array_key_exists('one_second_disabled', $payload)) {
                $disabled = $payload['one_second_disabled'];
                if (!is_array($disabled) || !array_is_list($disabled)
                    || count($disabled) > count($this->recordingIDs($config))) {
                    throw new RuntimeException('invalid 1s instrument selection');
                }
                $seen = [];
                $ids = $this->recordingIDs($config);
                foreach ($disabled as $id) {
                    if (!is_string($id) || !in_array($id, $ids, true) || isset($seen[$id])) {
                        throw new RuntimeException('unknown or duplicate 1s instrument');
                    }
                    $seen[$id] = true;
                }
                $config['one_second_disabled'] = $disabled;
            }

            $chartConfigured = $config['chart_timeframes'] ?? $this->defaultTimeframes();
            $chartRequested = is_array($chartConfigured) ? $chartConfigured : $this->defaultTimeframes();
            $chartEnabled = $this->orderedSubset($enabled, $chartRequested);
            if ($chartEnabled === []) {
                $chartEnabled = ['1m'];
            }
            $config['chart_timeframes'] = $chartEnabled;

            AtomicFile::writeJson($this->config->configPath(), $config);

            return [
                'saved' => true,
                'enabled' => $enabled,
                'chartEnabled' => $chartEnabled,
            ];
        });
    }

    public function chartTimeframes(): array
    {
        $available = $this->availableTimeframes();
        $defaults = $this->defaultTimeframes();
        $config = $this->getConfig();

        $candleConfigured = $config['timeframes'] ?? $defaults;
        $candleEnabled = is_array($candleConfigured) && $candleConfigured !== []
            ? $this->orderedSubset($available, array_values(array_unique(array_merge($candleConfigured, ['5s']))))
            : $this->orderedSubset($available, array_merge($defaults, ['5s']));

        $chartConfigured = $config['chart_timeframes'] ?? $defaults;
        $chartEnabled = is_array($chartConfigured) && $chartConfigured !== []
            ? $this->orderedSubset($candleEnabled, $chartConfigured)
            : $this->orderedSubset($candleEnabled, $defaults);
        if ($chartEnabled === [] && in_array('1m', $candleEnabled, true)) {
            $chartEnabled = ['1m'];
        }

        return [
            'version' => $this->configVersion($config),
            'available' => $available,
            'enabled' => $chartEnabled,
            'candleEnabled' => $candleEnabled,
            'defaults' => $defaults,
        ];
    }

    public function saveChartTimeframes(array $payload): array
    {
        return AtomicFile::withLock($this->config->configPath(), function () use ($payload): array {
            $available = $this->availableTimeframes();
            $requested = $payload['enabled'] ?? null;
            if (!is_array($requested) || $requested === []) {
                throw new RuntimeException('at least one chart display timeframe must remain enabled');
            }

            foreach ($requested as $timeframe) {
                if (!is_string($timeframe) || !in_array($timeframe, $available, true)) {
                    throw new RuntimeException('unknown chart display timeframe');
                }
            }

            $config = $this->readConfigUnlocked();
            if (array_key_exists('expected_version', $payload) && (!is_string($payload['expected_version'])
                || !hash_equals($this->configVersion($config), $payload['expected_version']))) {
                throw new RuntimeException('Market configuration changed; reload before saving');
            }
            $candleConfigured = $config['timeframes'] ?? $this->defaultTimeframes();
            $candleEnabled = is_array($candleConfigured)
                ? $this->orderedSubset($available, array_values(array_unique(array_merge($candleConfigured, ['5s']))))
                : $this->orderedSubset($available, array_merge($this->defaultTimeframes(), ['5s']));

            foreach ($requested as $timeframe) {
                if (!in_array($timeframe, $candleEnabled, true)) {
                    throw new RuntimeException(
                        'chart timeframe ' . $timeframe . ' requires Candle Formation to be enabled first'
                    );
                }
            }

            $enabled = $this->orderedSubset($candleEnabled, $requested);
            if ($enabled === []) {
                throw new RuntimeException('at least one chart display timeframe must remain enabled');
            }

            $config['timeframes'] = $this->orderedSubset($available, array_values(array_unique(array_merge($candleEnabled, ['5s']))));
            $config['chart_timeframes'] = $enabled;
            AtomicFile::writeJson($this->config->configPath(), $config);

            return [
                'saved' => true,
                'enabled' => $enabled,
            ];
        });
    }

    private function availableTimeframes(): array
    {
        // Include canonical 5s so Admin can expose it without controlling its recorder.
        return [
            '1s', '5s', '15s', '30s',
            '1m', '2m', '3m', '5m', '10m', '15m', '30m', '45m',
            '1h', '2h', '3h', '4h',
            '1D', '1W', '1M',
        ];
    }

    private function defaultTimeframes(): array
    {
        return ['15s', '30s', '1m', '2m', '3m', '5m', '15m', '30m', '1h', '1D'];
    }

    private function orderedSubset(array $order, array $requested): array
    {
        $enabled = [];
        foreach ($order as $timeframe) {
            if (in_array($timeframe, $requested, true)) {
                $enabled[] = $timeframe;
            }
        }
        return $enabled;
    }

    public function saveActiveMarkets(array $payload): array
    {
        return AtomicFile::withLock($this->config->configPath(), function () use ($payload): array {
            $available = ['NIFTY', 'BANKNIFTY', 'MIDCPNIFTY', 'FINNIFTY', 'SENSEX', 'BANKEX'];
            $requested = $payload['active'] ?? null;
            if (!is_array($requested)) {
                throw new RuntimeException('active markets must be an array');
            }

            $active = [];
            foreach ($requested as $symbol) {
                if (!is_string($symbol)) {
                    throw new RuntimeException('active market names must be strings');
                }
                $normalized = strtoupper(trim($symbol));
                if (!in_array($normalized, $available, true)) {
                    throw new RuntimeException('unknown active market: ' . $normalized);
                }
                if (!in_array($normalized, $active, true)) {
                    $active[] = $normalized;
                }
            }
            if ($active === []) {
                throw new RuntimeException('at least one market must remain active');
            }

            $config = $this->readConfigUnlocked();
            if (array_key_exists('expected_version', $payload) && (!is_string($payload['expected_version'])
                || !hash_equals($this->configVersion($config), $payload['expected_version']))) {
                throw new RuntimeException('Market configuration changed; reload before saving');
            }
            $config['active_markets'] = $active;
            AtomicFile::writeJson($this->config->configPath(), $config);

            return [
                'saved' => true,
                'active' => $active,
            ];
        });
    }


    public function customIndicators(): array
    {
        return AtomicFile::withLock($this->config->indicatorCatalogPath(), function (): array {
            $catalog = $this->loadIndicatorCatalog();
            $items = is_array($catalog['indicators'] ?? null) ? $catalog['indicators'] : [];

            return [
                'schema' => 'QNEXT.INDICATORS/1',
                'revision' => (int) ($catalog['revision'] ?? 0),
                'kinds' => [
                    [
                        'id' => 'pine-v6',
                        'label' => 'Pine Script v6',
                    ],
                    [
                        'id' => 'indie-v5',
                        'label' => 'Indie Script v5 (source only)',
                    ],
                    [
                        'id' => 'adaptive-ema-qalg',
                        'label' => 'Adaptive EMA [QALG]',
                    ],
                ],
                'indicators' => array_values($items),
            ];
        });
    }

    public function createCustomIndicator(array $payload): array
    {
        return AtomicFile::withLock($this->config->indicatorCatalogPath(), function () use ($payload): array {
            $catalog = $this->loadIndicatorCatalog();
            $this->assertIndicatorRevision($catalog, $payload['expected_revision'] ?? null);
            unset($payload['expected_revision']);
            $indicator = $this->validateIndicator($payload);
            $items = is_array($catalog['indicators'] ?? null) ? $catalog['indicators'] : [];

            foreach ($items as $existing) {
                if (is_array($existing) && ($existing['id'] ?? null) === $indicator['id']) {
                    throw new RuntimeException('custom indicator id already exists');
                }
            }

            $items[] = $indicator;
            $catalog['indicators'] = array_values($items);
            $catalog['revision'] = ((int) ($catalog['revision'] ?? 0)) + 1;
            $this->writeIndicatorCatalog($catalog);

            return [
                'saved' => true,
                'revision' => $catalog['revision'],
                'indicator' => $indicator,
            ];
        });
    }

    public function updateCustomIndicator(string $id, array $payload): array
    {
        return AtomicFile::withLock($this->config->indicatorCatalogPath(), function () use ($id, $payload): array {
            $catalog = $this->loadIndicatorCatalog();
            $this->assertIndicatorRevision($catalog, $payload['expected_revision'] ?? null);
            unset($payload['expected_revision']);
            $items = is_array($catalog['indicators'] ?? null) ? $catalog['indicators'] : [];
            $found = false;
            $updated = null;

            foreach ($items as $index => $existing) {
                if (!is_array($existing) || ($existing['id'] ?? null) !== $id) {
                    continue;
                }

                $candidate = array_replace_recursive($existing, $payload);
                $candidate['id'] = $id;
                $updated = $this->validateIndicator($candidate);
                $items[$index] = $updated;
                $found = true;
                break;
            }

            if (!$found || $updated === null) {
                throw new RuntimeException('custom indicator not found');
            }

            $catalog['indicators'] = array_values($items);
            $catalog['revision'] = ((int) ($catalog['revision'] ?? 0)) + 1;
            $this->writeIndicatorCatalog($catalog);

            return [
                'saved' => true,
                'revision' => $catalog['revision'],
                'indicator' => $updated,
            ];
        });
    }

    public function deleteCustomIndicator(string $id, ?int $expectedRevision = null): array
    {
        return AtomicFile::withLock($this->config->indicatorCatalogPath(), function () use ($id, $expectedRevision): array {
            $catalog = $this->loadIndicatorCatalog();
            $this->assertIndicatorRevision($catalog, $expectedRevision);
            $items = is_array($catalog['indicators'] ?? null) ? $catalog['indicators'] : [];
            $remaining = [];
            $deleted = false;

            foreach ($items as $existing) {
                if (is_array($existing) && ($existing['id'] ?? null) === $id) {
                    $deleted = true;
                    continue;
                }
                $remaining[] = $existing;
            }

            if (!$deleted) {
                throw new RuntimeException('custom indicator not found');
            }

            $catalog['indicators'] = array_values($remaining);
            $catalog['revision'] = ((int) ($catalog['revision'] ?? 0)) + 1;
            $this->writeIndicatorCatalog($catalog);

            return [
                'deleted' => true,
                'revision' => $catalog['revision'],
                'id' => $id,
            ];
        });
    }

    private function assertIndicatorRevision(array $catalog, mixed $expected): void
    {
        if ($expected !== null && (!is_int($expected) || $expected !== (int) ($catalog['revision'] ?? 0))) {
            throw new RuntimeException('Indicator catalog changed; reload before saving');
        }
    }

    private function configVersion(array $config): string
    {
        return hash('sha256', json_encode($config, JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR));
    }

    public function configSnapshot(): array
    {
        return AtomicFile::withLock($this->config->configPath(), function (): array {
            $config = $this->readConfigUnlocked();
            return ['config' => $config, 'version' => $this->configVersion($config)];
        });
    }

    public function saveConfig(array $payload): array
    {
        return AtomicFile::withLock($this->config->configPath(), function () use ($payload): array {
            // Existing programmatic callers may still submit the legacy raw object.
            // The browser uses the revision-checked envelope exclusively.
            if (array_key_exists('expected_version', $payload)) {
                $expected = $payload['expected_version'];
                if (!is_string($expected) || !hash_equals($this->configVersion($this->readConfigUnlocked()), $expected)) {
                    throw new RuntimeException('Market configuration changed; reload before saving');
                }
                $payload = $payload['config'] ?? null;
                if (!is_array($payload)) throw new RuntimeException('Invalid configuration envelope');
            }
            foreach (['timeframes', 'nifty', 'synthetic'] as $key) {
                if (!array_key_exists($key, $payload)) {
                    throw new RuntimeException('market configuration is missing ' . $key);
                }
            }
            if (!is_array($payload['timeframes']) || $payload['timeframes'] === []) {
                throw new RuntimeException('market configuration requires timeframes');
            }
            if (!is_array($payload['nifty']) || !is_array($payload['synthetic'])) {
                throw new RuntimeException('nifty and synthetic configuration must be objects');
            }

            AtomicFile::writeJson($this->config->configPath(), $payload);

            return ['saved' => true];
        });
    }

    public function saveSecrets(array $payload): array
    {
        $stored = AtomicFile::writeSecrets($this->config->secretsPath(), $payload);
        $resilienceConfigured = false;

        if (in_array('DHAN_CLIENT_ID', $stored, true) || in_array('DHAN_ACCESS_TOKEN', $stored, true)) {
            $resilienceConfigured = $this->ensureAutoResilienceConfig();
        }

        return [
            'stored' => $stored,
            'resilienceConfigured' => $resilienceConfigured,
        ];
    }

    public function verifyDhanStandby(): array
    {
        $feed = $this->feedStatus();
        if (!($feed['ok'] ?? false) || !isset($feed['body']) || !is_array($feed['body'])) {
            return [
                'ok' => false,
                'reason' => $feed['error'] ?? 'market feed status unavailable',
            ];
        }

        $body = $feed['body'];
        if (!(bool) ($body['resilience_configured'] ?? false)) {
            return [
                'ok' => false,
                'reason' => 'Dhan resilience is not configured in the running Market Core',
            ];
        }

        $niftyID = is_string($body['nifty_instrument_id'] ?? null)
            ? $body['nifty_instrument_id']
            : 'NSE:NIFTY50';
        $resilience = is_array($body['resilience'] ?? null) ? $body['resilience'] : [];
        $providers = is_array($resilience['providers'] ?? null) ? $resilience['providers'] : [];
        $dhan = is_array($providers['dhan'] ?? null) ? $providers['dhan'] : [];
        $authorities = is_array($resilience['active_authorities'] ?? null)
            ? $resilience['active_authorities']
            : [];

        $lastEventMS = (int) ($dhan['last_event_time_ms'] ?? 0);
        $ageMS = $lastEventMS > 0 ? max(0, (int) floor(microtime(true) * 1000) - $lastEventMS) : null;
        $received = (int) ($dhan['received'] ?? 0);
        $errors = (int) ($dhan['errors'] ?? 0);
        $authority = is_string($authorities[$niftyID] ?? null) ? $authorities[$niftyID] : null;
        $fresh = $ageMS !== null && $ageMS <= 5000 && $received > 0;

        return [
            'ok' => $fresh,
            'fresh' => $fresh,
            'ageMs' => $ageMS,
            'received' => $received,
            'errors' => $errors,
            'authority' => $authority,
            'niftyInstrumentId' => $niftyID,
            'safeForFailoverDrill' => $fresh && $authority === 'upstox',
            'reason' => $fresh
                ? 'Dhan standby is receiving fresh NIFTY quotes'
                : 'Dhan standby has not produced a fresh NIFTY quote yet',
        ];
    }

    /**
     * Read-only state for Admin → Market Data. Actual feed health is sourced
     * from Market Core, never inferred merely from a saved checkbox.
     */
    public function okxGoldState(): array
    {
        $feed = $this->feedStatus();
        $body = ($feed['ok'] ?? false) && is_array($feed['body'] ?? null)
            ? $feed['body'] : [];
        $runtime = is_array($body['okx_xauusd'] ?? null) ? $body['okx_xauusd'] : [];
        $supported = ($runtime['available'] ?? false) === true;
        $running = ($runtime['enabled'] ?? false) === true;
        $desired = $supported ? (($runtime['requested'] ?? false) === true) : false;
        $record1sSupported = array_key_exists('record_1s', $runtime);
        $runningRecord1s = ($runtime['record_1s'] ?? false) === true;
        $record1s = $runningRecord1s;
        $path = $this->config->okxGoldConfigPath();
        if (is_file($path)) {
            $raw = file_get_contents($path);
            if ($raw === false) {
                throw new RuntimeException('cannot read OKX gold configuration');
            }
            try {
                $stored = json_decode($raw, true, 512, JSON_THROW_ON_ERROR);
            } catch (JsonException $error) {
                throw new RuntimeException('stored OKX gold configuration is invalid JSON', 0, $error);
            }
            if (!is_array($stored) || !is_bool($stored['enabled'] ?? null)) {
                throw new RuntimeException('stored OKX gold configuration requires boolean enabled');
            }
            $desired = $stored['enabled'];
            if (array_key_exists('record_1s', $stored) && !is_bool($stored['record_1s'])) {
                throw new RuntimeException('stored OKX recording profile requires boolean record_1s');
            }
            $record1s = $stored['record_1s'] ?? false;
        }
        $instrument = $body['telemetry']['instruments']['OKX:XAUUSD-XPERP'] ?? null;
        $instrument = is_array($instrument) ? $instrument : [];
        $lastMS = (int) ($instrument['last_event_time_ms'] ?? 0);
        $lastReceivedMS = (int) ($instrument['last_received_time_ms'] ?? 0);
        $fresh = $running && $lastReceivedMS > 0 &&
            (((int) floor(microtime(true) * 1000)) - $lastReceivedMS) <= 30000;
        $controlAvailable = $this->service->controlMode() !== 'setup';
        return [
            'supported' => $supported,
            'configured' => $desired,
            'running_enabled' => $running,
            'live' => $fresh,
            'record_1s_supported' => $record1sSupported,
            'record_1s' => $record1s,
            'running_record_1s' => $runningRecord1s,
            'restart_required' => $supported && ($desired !== $running || ($record1sSupported && $record1s !== $runningRecord1s)),
            'can_restart' => $controlAvailable,
            'last_trade_ms' => $lastMS > 0 ? $lastMS : null,
            'last_price' => isset($instrument['price']) && is_numeric($instrument['price'])
                ? (float) $instrument['price'] : null,
            'instrument_id' => 'OKX:XAUUSD-XPERP',
            'message' => !$supported
                ? 'Deploy a Market Core release containing the OKX gold adapter before enabling this feed.'
                : (($runtime['config_error'] ?? '') !== ''
                    ? 'Market Core rejected the OKX configuration: ' . $runtime['config_error']
                    : ($fresh ? 'Live trades received recently.' : ($running
                        ? 'Enabled; waiting for recent trades or feed is stale.'
                        : 'Gold feed is disabled.'))),
        ];
    }

    /**
     * Admin mutation is boolean-only, authenticated at the Ops API route,
     * persisted in the private market config directory, then restarted using
     * the existing direct/cron supervisor. No broker secrets are modified.
     */
    public function setOKXGold(bool $enabled, ?bool $record1s = null): array
    {
        $state = $this->okxGoldState();
        if (!$state['supported']) {
            throw new RuntimeException('OKX XAUUSD is not supported by the running Market Core release. Deploy PR #171 first.');
        }
        if (!$state['can_restart']) {
            throw new RuntimeException('Market Core restart control is unavailable; no setting was changed.');
        }
        if ($record1s !== null && !$state['record_1s_supported']) {
            throw new RuntimeException('1s recording requires a compatible Market Core release.');
        }
        $desiredRecord1s = $record1s ?? $state['record_1s'];
        if ($state['configured'] === $enabled && $state['record_1s'] === $desiredRecord1s && !$state['restart_required']) {
            return ['saved' => true, 'changed' => false, 'restart_queued' => false, 'state' => $state];
        }
        $setting = ['enabled' => $enabled];
        if ($record1s !== null || $desiredRecord1s) $setting['record_1s'] = $desiredRecord1s;
        AtomicFile::writeJson($this->config->okxGoldConfigPath(), $setting);
        try {
            $restart = $this->serviceAction('restart');
        } catch (RuntimeException $error) {
            // The desired setting stays persistent for a later operator retry.
            throw new RuntimeException('OKX setting saved, but restart failed: ' . $error->getMessage(), 0, $error);
        }
        return [
            'saved' => true,
            'changed' => true,
            'restart_queued' => str_contains(strtolower((string) $restart['output']), 'queued'),
            'restart_output' => $restart['output'],
            'configured' => $enabled,
            'verified_live' => false,
        ];
    }

    // Independently controlled USDT-settled gold swap; never overwrites XAUUSD X-Perp.
        public function okxSwapState(): array
    {
        $feed = $this->feedStatus();
        $body = ($feed['ok'] ?? false) && is_array($feed['body'] ?? null)
            ? $feed['body'] : [];
        $runtime = is_array($body['okx_xauusdt'] ?? null) ? $body['okx_xauusdt'] : [];
        $supported = ($runtime['available'] ?? false) === true;
        $running = ($runtime['enabled'] ?? false) === true;
        $desired = $supported ? (($runtime['requested'] ?? false) === true) : false;
        $record1sSupported = array_key_exists('record_1s', $runtime);
        $runningRecord1s = ($runtime['record_1s'] ?? false) === true;
        $record1s = $runningRecord1s;
        $path = $this->config->okxSwapConfigPath();
        if (is_file($path)) {
            $raw = file_get_contents($path);
            if ($raw === false) {
                throw new RuntimeException('cannot read OKX swap configuration');
            }
            try {
                $stored = json_decode($raw, true, 512, JSON_THROW_ON_ERROR);
            } catch (JsonException $error) {
                throw new RuntimeException('stored OKX swap configuration is invalid JSON', 0, $error);
            }
            if (!is_array($stored) || !is_bool($stored['enabled'] ?? null)) {
                throw new RuntimeException('stored OKX swap configuration requires boolean enabled');
            }
            $desired = $stored['enabled'];
            if (array_key_exists('record_1s', $stored) && !is_bool($stored['record_1s'])) {
                throw new RuntimeException('stored OKX recording profile requires boolean record_1s');
            }
            $record1s = $stored['record_1s'] ?? false;
        }
        $instrument = $body['telemetry']['instruments']['OKX:XAU-USDT-SWAP'] ?? null;
        $instrument = is_array($instrument) ? $instrument : [];
        $lastMS = (int) ($instrument['last_event_time_ms'] ?? 0);
        $lastReceivedMS = (int) ($instrument['last_received_time_ms'] ?? 0);
        $fresh = $running && $lastReceivedMS > 0 &&
            (((int) floor(microtime(true) * 1000)) - $lastReceivedMS) <= 30000;
        $controlAvailable = $this->service->controlMode() !== 'setup';
        return [
            'supported' => $supported,
            'configured' => $desired,
            'running_enabled' => $running,
            'live' => $fresh,
            'record_1s_supported' => $record1sSupported,
            'record_1s' => $record1s,
            'running_record_1s' => $runningRecord1s,
            'restart_required' => $supported && ($desired !== $running || ($record1sSupported && $record1s !== $runningRecord1s)),
            'can_restart' => $controlAvailable,
            'last_trade_ms' => $lastMS > 0 ? $lastMS : null,
            'last_price' => isset($instrument['price']) && is_numeric($instrument['price'])
                ? (float) $instrument['price'] : null,
            'instrument_id' => 'OKX:XAU-USDT-SWAP',
            'message' => !$supported
                ? 'Deploy a Market Core release containing the OKX USDT gold swap adapter before enabling this feed.'
                : (($runtime['config_error'] ?? '') !== ''
                    ? 'Market Core rejected the OKX configuration: ' . $runtime['config_error']
                    : ($fresh ? 'Live trades received recently.' : ($running
                        ? 'Enabled; waiting for recent trades or feed is stale.'
                        : 'USDT swap feed is disabled.'))),
        ];
    }

    /**
     * Admin mutation is boolean-only, authenticated at the Ops API route,
     * persisted in the private market config directory, then restarted using
     * the existing direct/cron supervisor. No broker secrets are modified.
     */
    public function setOKXSwap(bool $enabled, ?bool $record1s = null): array
    {
        $state = $this->okxSwapState();
        if (!$state['supported']) {
            throw new RuntimeException('OKX XAU-USDT-SWAP is unavailable in the running Market Core release; deploy the swap-enabled release first.');
        }
        if (!$state['can_restart']) {
            throw new RuntimeException('Market Core restart control is unavailable; no setting was changed.');
        }
        if ($record1s !== null && !$state['record_1s_supported']) {
            throw new RuntimeException('1s recording requires a compatible Market Core release.');
        }
        $desiredRecord1s = $record1s ?? $state['record_1s'];
        if ($state['configured'] === $enabled && $state['record_1s'] === $desiredRecord1s && !$state['restart_required']) {
            return ['saved' => true, 'changed' => false, 'restart_queued' => false, 'state' => $state];
        }
        $setting = ['enabled' => $enabled];
        if ($record1s !== null || $desiredRecord1s) $setting['record_1s'] = $desiredRecord1s;
        AtomicFile::writeJson($this->config->okxSwapConfigPath(), $setting);
        try {
            $restart = $this->serviceAction('restart');
        } catch (RuntimeException $error) {
            // The desired setting stays persistent for a later operator retry.
            throw new RuntimeException('OKX setting saved, but restart failed: ' . $error->getMessage(), 0, $error);
        }
        return [
            'saved' => true,
            'changed' => true,
            'restart_queued' => str_contains(strtolower((string) $restart['output']), 'queued'),
            'restart_output' => $restart['output'],
            'configured' => $enabled,
            'verified_live' => false,
        ];
    }

    public function serviceAction(string $action): array
    {
        if (!in_array($action, ['start', 'stop', 'restart'], true)) {
            throw new RuntimeException('unsupported service action');
        }
        $result = $this->service->run($action);
        if (!$result['ok']) {
            throw new RuntimeException($result['error'] ?: 'service action failed');
        }

        return $result;
    }

    public function smoke(): array
    {
        $probes = [
            'health' => $this->probe('/health'),
            'ready' => $this->probe('/ready'),
            'version' => $this->probe('/version'),
        ];

        $ok = true;
        foreach ($probes as $probe) {
            $ok = $ok && $probe['ok'];
        }

        return ['ok' => $ok, 'probes' => $probes];
    }

    public function activate(string $version): array
    {
        $result = $this->service->run('activate', $version);
        if (!$result['ok']) {
            throw new RuntimeException($result['error'] ?: 'release activation failed');
        }

        return [
            'ok' => true,
            'version' => $version,
            'output' => $result['output'],
        ];
    }

    public function rollback(): array
    {
        $result = $this->service->run('rollback');
        if (!$result['ok']) {
            throw new RuntimeException($result['error'] ?: 'rollback failed');
        }

        return ['ok' => true, 'output' => $result['output']];
    }


    private function loadIndicatorCatalog(): array
    {
        $path = $this->config->indicatorCatalogPath();
        if (!is_file($path)) {
            foreach ($this->config->indicatorCatalogCandidates() as $candidate) {
                if (!is_file($candidate)) {
                    continue;
                }
                $raw = file_get_contents($candidate);
                if (!is_string($raw) || trim($raw) === '') {
                    continue;
                }
                try {
                    $decoded = json_decode($raw, true, 512, JSON_THROW_ON_ERROR);
                } catch (JsonException) {
                    continue;
                }
                if (is_array($decoded)) {
                    AtomicFile::writeJson($path, $decoded);
                    break;
                }
            }
        }

        if (!is_file($path)) {
            return [
                'schema' => 'QNEXT.INDICATORS/1',
                'revision' => 0,
                'indicators' => [],
            ];
        }

        $raw = file_get_contents($path);
        if (!is_string($raw)) {
            throw new RuntimeException('cannot read custom indicator catalog');
        }
        try {
            $decoded = json_decode($raw, true, 512, JSON_THROW_ON_ERROR);
        } catch (JsonException $error) {
            throw new RuntimeException('stored custom indicator catalog is invalid JSON', 0, $error);
        }
        if (!is_array($decoded)) {
            throw new RuntimeException('stored custom indicator catalog must be an object');
        }

        return $decoded;
    }

    private function writeIndicatorCatalog(array $catalog): void
    {
        $catalog['schema'] = 'QNEXT.INDICATORS/1';
        $catalog['revision'] = max(0, (int) ($catalog['revision'] ?? 0));
        $catalog['indicators'] = array_values(
            is_array($catalog['indicators'] ?? null) ? $catalog['indicators'] : []
        );
        AtomicFile::writeJson($this->config->indicatorCatalogPath(), $catalog);
    }

    private function validateIndicator(array $payload): array
    {
        $id = $payload['id'] ?? null;
        $name = $payload['name'] ?? null;
        $kind = $payload['kind'] ?? null;

        if (!is_string($id) || !preg_match('/^[a-z0-9][a-z0-9-]{0,63}$/', $id)) {
            throw new RuntimeException('custom indicator id must use lowercase letters, numbers and hyphens');
        }
        if (!is_string($name) || trim($name) === '' || strlen(trim($name)) > 120) {
            throw new RuntimeException('custom indicator name is required and must be 120 characters or fewer');
        }
        if (!in_array($kind, ['adaptive-ema-qalg', 'pine-v6', 'indie-v5'], true)) {
            throw new RuntimeException('unsupported custom indicator kind');
        }

        $common = [
            'id' => $id,
            'name' => trim($name),
            'category' => 'QNext',
            'kind' => $kind,
            'enabled' => isset($payload['enabled']) ? (bool) $payload['enabled'] : true,
            'description' => is_string($payload['description'] ?? null)
                ? substr(trim((string) $payload['description']), 0, 500)
                : '',
            'attribution' => is_string($payload['attribution'] ?? null)
                ? substr(trim((string) $payload['attribution']), 0, 120)
                : '',
            'license' => is_string($payload['license'] ?? null)
                ? substr(trim((string) $payload['license']), 0, 80)
                : '',
            'licenseUrl' => is_string($payload['licenseUrl'] ?? null)
                ? substr(trim((string) $payload['licenseUrl']), 0, 300)
                : '',
        ];

        // Indie is an inert, administrator-managed source artifact until an
        // independently certified runtime exists. Never enable or publish it.
        if ($kind === 'indie-v5') {
            $script = $payload['script'] ?? null;
            if (!is_string($script) || trim($script) === '' || strlen($script) > 262144) {
                throw new RuntimeException('Indie source is required and must be 256 KiB or smaller');
            }
            if (!preg_match('/\\A(?:\\xEF\\xBB\\xBF)?[ \\t]*#[ \\t]*indie:lang_version[ \\t]*=[ \\t]*5[ \\t]*\\r?(?:\\n|$)/', $script)) {
                throw new RuntimeException('Indie source must begin with # indie:lang_version = 5');
            }
            if (!empty($payload['enabled'])) {
                throw new RuntimeException('Indie runtime is unavailable; source-only scripts cannot be enabled');
            }
            $common['enabled'] = false;
            return $common + [
                'language' => 'indie',
                'script' => str_replace("\r\n", "\n", $script),
            ];
        }

        if ($kind === 'pine-v6') {
            $script = $payload['script'] ?? null;
            if (!is_string($script) || trim($script) === '') {
                throw new RuntimeException('Pine Script source is required');
            }
            if (strlen($script) > 262144) {
                throw new RuntimeException('Pine Script source must be 256 KiB or smaller');
            }
            if (!preg_match('/^\\s*\\/\\/@version=6\\b/m', $script)) {
                throw new RuntimeException('Pine Script must declare //@version=6');
            }
            if (!preg_match('/\\b(indicator|strategy)\\s*\\(/', $script)) {
                throw new RuntimeException('Pine Script must declare indicator() or strategy()');
            }

            return $common + [
                'language' => 'pine',
                'script' => str_replace("\r\n", "\n", $script),
            ];
        }

        $defaults = is_array($payload['defaults'] ?? null) ? $payload['defaults'] : [];
        $source = $defaults['priceSource'] ?? 'close';
        if (!is_string($source) || !in_array($source, ['close', 'open', 'high', 'low', 'hl2', 'hlc3', 'ohlc4'], true)) {
            throw new RuntimeException('invalid price source');
        }

        $intValue = static function (array $values, string $key, int $fallback, int $min, int $max): int {
            $value = $values[$key] ?? $fallback;
            if (!is_int($value) && !is_float($value)) {
                throw new RuntimeException($key . ' must be numeric');
            }
            $value = (int) round((float) $value);
            if ($value < $min || $value > $max) {
                throw new RuntimeException($key . ' is outside the allowed range');
            }
            return $value;
        };
        $floatValue = static function (array $values, string $key, float $fallback, float $min, float $max): float {
            $value = $values[$key] ?? $fallback;
            if (!is_int($value) && !is_float($value)) {
                throw new RuntimeException($key . ' must be numeric');
            }
            $value = (float) $value;
            if (!is_finite($value) || $value < $min || $value > $max) {
                throw new RuntimeException($key . ' is outside the allowed range');
            }
            return $value;
        };
        $colorValue = static function (array $values, string $key, string $fallback): string {
            $value = $values[$key] ?? $fallback;
            if (!is_string($value) || !preg_match('/^#[0-9A-Fa-f]{6}$/', $value)) {
                throw new RuntimeException($key . ' must be a six-digit hex color');
            }
            return strtolower($value);
        };

        return $common + [
            'language' => 'qnext',
            'defaults' => [
                'priceSource' => $source,
                'emaLength' => $intValue($defaults, 'emaLength', 20, 1, 1000),
                'lookbackPeriod' => $intValue($defaults, 'lookbackPeriod', 30, 2, 1000),
                'stddevMultiplier' => $floatValue($defaults, 'stddevMultiplier', 2.0, 0.1, 20.0),
                'atrLength' => $intValue($defaults, 'atrLength', 14, 1, 1000),
                'atrMultiplier' => $floatValue($defaults, 'atrMultiplier', 1.5, 0.1, 20.0),
                'upColor' => $colorValue($defaults, 'upColor', '#00ffaa'),
                'downColor' => $colorValue($defaults, 'downColor', '#ff0000'),
                'colorBars' => isset($defaults['colorBars']) ? (bool) $defaults['colorBars'] : true,
            ],
        ];
    }

    private function ensureAutoResilienceConfig(): bool
    {
        $market = $this->getConfig();
        $nifty = is_array($market['nifty'] ?? null) ? $market['nifty'] : [];
        $synthetic = is_array($market['synthetic'] ?? null) ? $market['synthetic'] : [];

        $markets = is_array($market['markets'] ?? null) ? $market['markets'] : [];
        foreach ($markets as $entry) {
            if (!is_array($entry) || strcasecmp((string) ($entry['symbol'] ?? ''), 'NIFTY') !== 0) {
                continue;
            }
            $nifty = is_array($entry['underlying'] ?? null) ? $entry['underlying'] : [];
            $synthetic = is_array($entry['synthetic'] ?? null) ? $entry['synthetic'] : [];
            break;
        }

        $auto = $synthetic['auto'] ?? null;

        if (!is_array($auto)) {
            return false;
        }

        $instrumentID = $nifty['instrument_id'] ?? null;
        if (!is_string($instrumentID) || trim($instrumentID) === '') {
            throw new RuntimeException('cannot configure Dhan resilience without NIFTY instrument_id');
        }

        AtomicFile::writeJson($this->config->resilienceConfigPath(), [
            'version' => 'q3.resilience.v1',
            'max_staleness_ms' => 2000,
            'gap_recovery_ms' => 2000,
            'dhan_poll_interval_ms' => 1000,
            'instruments' => [[
                'instrument_id' => $instrumentID,
                'dhan_provider_key' => 'IDX_I|13|INDEX',
                'recoverable' => true,
            ]],
            'failover_pending_ms' => 1000,
            'failback_pending_ms' => 5000,
            'authority_cooldown_ms' => 10000,
            'authority_policy_version' => 'q3-authority-v1',
        ]);

        return true;
    }

    private function seedDefaultConfig(string $path): void
    {
        foreach ($this->config->configCandidates() as $candidate) {
            if (!is_file($candidate)) {
                continue;
            }

            $contents = file_get_contents($candidate);
            if ($contents === false || trim($contents) === '') {
                continue;
            }

            try {
                $decoded = json_decode($contents, true, 512, JSON_THROW_ON_ERROR);
            } catch (JsonException) {
                continue;
            }

            if (is_array($decoded)) {
                AtomicFile::writeJson($path, $decoded);
                return;
            }
        }
    }

    private function tailLog(string $path, int $maxLines, int $maxBytes): array
    {
        if (!is_file($path) || !is_readable($path)) {
            return [];
        }

        $handle = fopen($path, 'rb');
        if ($handle === false) {
            return [];
        }

        try {
            $size = filesize($path);
            if (is_int($size) && $size > $maxBytes) {
                fseek($handle, -$maxBytes, SEEK_END);
                fgets($handle);
            }

            $contents = stream_get_contents($handle);
            if (!is_string($contents) || $contents === '') {
                return [];
            }

            $lines = preg_split('/\R/', trim($contents)) ?: [];
            $lines = array_slice($lines, -$maxLines);

            return array_values(array_map(
                static function (string $line): string {
                    $line = preg_replace(
                        '~\bBearer\s+\S+~i',
                        'Bearer [REDACTED]',
                        $line,
                    ) ?? $line;
                    $line = preg_replace(
                        '/((?:access[_ -]?token|authorization|api[_ -]?key|client[_ -]?secret)\s*[:=]\s*)\S+/i',
                        '$1[REDACTED]',
                        $line,
                    ) ?? $line;
                    return substr($line, 0, 2000);
                },
                $lines,
            ));
        } finally {
            fclose($handle);
        }
    }

    private function probe(string $path): array
    {
        return $this->requestCore($path, 'GET', null, 2.0);
    }

    private function requestCore(
        string $path,
        string $method,
        ?array $payload,
        float $timeout,
    ): array {
        $url = $this->config->marketCoreUrl . $path;
        $headers = "Accept: application/json\r\n";
        $content = null;
        if ($payload !== null) {
            $content = json_encode($payload, JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR);
            $headers .= "Content-Type: application/json\r\n";
        }

        $http = [
            'method' => $method,
            'timeout' => $timeout,
            'ignore_errors' => true,
            'header' => $headers,
        ];
        if ($content !== null) {
            $http['content'] = $content;
        }

        $context = stream_context_create(['http' => $http]);
        $body = @file_get_contents($url, false, $context);
        $status = $this->responseStatus($http_response_header ?? []);
        if ($body === false) {
            return ['ok' => false, 'status' => $status ?: null, 'error' => 'connection failed'];
        }

        $decoded = json_decode($body, true);
        return [
            'ok' => $status >= 200 && $status < 300,
            'status' => $status,
            'body' => is_array($decoded) ? $decoded : $body,
        ];
    }

    private function responseStatus(array $headers): int
    {
        foreach ($headers as $header) {
            if (preg_match('/^HTTP\/\S+\s+(\d{3})/', $header, $matches)) {
                return (int) $matches[1];
            }
        }

        return 0;
    }
}
