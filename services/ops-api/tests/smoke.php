<?php

declare(strict_types=1);

use QNext\Ops\AtomicFile;
use QNext\Ops\Auth;
use QNext\Ops\OpsConfig;
use QNext\Ops\OpsController;
use QNext\Ops\IntelligenceLabControl;
use QNext\Ops\ReleaseCatalog;
use QNext\Ops\ServiceControl;

require_once dirname(__DIR__) . '/bootstrap.php';
require_once dirname(__DIR__) . '/src/IntelligenceLabControl.php';
require_once dirname(__DIR__) . '/src/SessionPolicy.php';
require_once dirname(__DIR__) . '/src/DirectFeedConfig.php';
require_once dirname(__DIR__) . '/src/AdminAudit.php';

function expect(bool $condition, string $message): void
{
    if (!$condition) {
        fwrite(STDERR, $message . PHP_EOL);
        exit(1);
    }
}

$root = sys_get_temp_dir() . '/qnext-ops-' . bin2hex(random_bytes(4));
mkdir($root . '/releases/r1', 0750, true);
mkdir($root . '/releases/r2', 0750, true);
symlink($root . '/releases/r2', $root . '/current');

$config = new OpsConfig(
    $root,
    $root . '/public',
    'http://127.0.0.1:65535',
    'token',
    $root . '/missing-helper',
);

$sessionPolicy = new \QNext\Ops\SessionPolicy($root . '/config/session-policy.json');
$auditFile = $root . '/audit-fixture.jsonl';
$audit = new \QNext\Ops\AdminAudit($auditFile);
expect($audit->events() === [], 'empty audit');
expect($audit->record('PUT', 'config', 200) && $audit->record('POST', 'service', 400), 'audit writes');
expect(count($audit->events()) === 2 && $audit->events()[0]['http_status'] === 400, 'audit response order');
unlink($auditFile);
if (!is_dir($root . '/config')) {
    mkdir($root . '/config', 0750, true);
}
$stagedDirect = new \QNext\Ops\DirectFeedConfig($root . '/config/qnext-bitunix-test.json');
$stagedRow = ['adapter' => 'bitunix-perpetual', 'instrument_id' => 'BITUNIX:BTCUSDT', 'provider_key' => 'BTCUSDT', 'enabled' => false, 'record_1s' => false];
$stagedSaved = $stagedDirect->save(['expected_version' => $stagedDirect->read()['version'], 'feeds' => [$stagedRow]]);
expect($stagedSaved['feeds'] === [$stagedRow], 'Bitunix staging config roundtrip');
try {
    $stagedDirect->save(['expected_version' => $stagedSaved['version'], 'feeds' => [array_replace($stagedRow, ['provider_key' => 'XAUUSDT', 'instrument_id' => 'BITUNIX:XAUUSDT'])]]);
    throw new LogicException('unreviewed Bitunix pair accepted');
} catch (RuntimeException $expected) {
    expect($stagedDirect->read()['version'] === $stagedSaved['version'], 'rejected Bitunix mutation must not change configuration');
}
$direct = new \QNext\Ops\DirectFeedConfig($root . '/config/qnext-direct-feeds.json');
$directInitial = $direct->read();
expect($directInitial['feeds'] === [] && $directInitial['max_feeds'] === 8, 'direct defaults must be empty');
$directRow = ['adapter' => 'okx-linear-swap', 'instrument_id' => 'OKX:BTC-USDT-SWAP', 'provider_key' => 'BTC-USDT-SWAP', 'enabled' => true, 'record_1s' => true];
$directSaved = $direct->save(['expected_version' => $directInitial['version'], 'feeds' => [$directRow]]);
expect($directSaved['feeds'] === [$directRow] && $directSaved['activation'] === 'restart_required', 'direct desired state must persist without claiming runtime activation');
foreach ([
    ['expected_version' => $directInitial['version'], 'feeds' => []],
    ['expected_version' => $directSaved['version'], 'feeds' => [$directRow, $directRow]],
    ['expected_version' => $directSaved['version'], 'feeds' => [array_replace($directRow, ['instrument_id' => 'OKX:XAU-USDT-SWAP', 'provider_key' => 'XAU-USDT-SWAP'])]],
] as $invalidDirect) {
    try {
        $direct->save($invalidDirect);
        expect(false, 'invalid direct mutation must fail');
    } catch (RuntimeException $error) {
        expect($direct->read()['version'] === $directSaved['version'], 'rejected direct mutation must not change configuration');
    }
}
$directDisabled = $direct->save(['expected_version' => $directSaved['version'], 'feeds' => [array_replace($directRow, ['enabled' => false])]]);
expect($directDisabled['feeds'][0]['enabled'] === false, 'direct disable must persist');
$initial = $sessionPolicy->read();
expect($initial['version'] === 'builtin-dec07-2026', 'missing policy must use built-in rules');
$future = (new DateTimeImmutable('now', new DateTimeZone('Asia/Kolkata')))->modify('+1 year')->format('Y-m-d');
$rule = ['expected_version' => $initial['version'], 'effective_from' => $future, 'derivative_close_minute' => 50, 'index_expiry_close_minute' => 35, 'source' => 'test notice'];
$saved = $sessionPolicy->append($rule);
expect($saved['activation'] === 'future_reload_pending', 'policy must not claim live activation');
expect($sessionPolicy->read()['rules'][0]['derivative_close_minute'] === 50, 'policy must persist');
try {
    $sessionPolicy->append($rule);
    expect(false, 'stale policy version must be rejected');
} catch (RuntimeException $error) {
    expect(str_contains($error->getMessage(), 'reload'), 'stale version must require reload');
}
$rule['expected_version'] = $saved['policy']['version'];
try {
    $sessionPolicy->append($rule);
    expect(false, 'historical/duplicate effective date must be rejected');
} catch (RuntimeException $error) {
    expect(str_contains($error->getMessage(), 'later effective date'), 'date validation must reject duplicate rules');
}
expect(count($sessionPolicy->read()['rules']) === 1, 'failed saves must not mutate stored rules');
$rolled = $sessionPolicy->append(['expected_version' => $saved['policy']['version'], 'rollback_last' => 'rule']);
expect($rolled['policy']['rules'] === [] && $rolled['policy']['version'] !== $saved['policy']['version'], 'future rollback must create a new revision');
expect(count(glob($root . '/config/session-policy-archive/*.json')) === 2, 'prior policy versions must be archived');
if ((new DateTimeImmutable('now', new DateTimeZone('Asia/Kolkata')))->format('Y-m-d') < '2027-01-01') {
    $calendar = ['calendar_id' => 'NSE_FO', 'year' => 2027, 'source' => 'test notice', 'holidays' => [['date' => '2027-01-26', 'name' => 'test closure']]];
    $extension = $sessionPolicy->append(['expected_version' => $rolled['policy']['version'], 'calendar_year' => $calendar]);
    expect($extension['policy']['calendar_years'][0] === $calendar, 'calendar extension must persist');
    $removed = $sessionPolicy->append(['expected_version' => $extension['policy']['version'], 'rollback_last' => 'calendar']);
    expect($removed['policy']['calendar_years'] === [], 'future calendar rollback must preserve prior policy');
}


mkdir($root . '/logs', 0750, true);
file_put_contents($root . '/logs/data-collector.log', "2026/12/01 03:45:00 SYN+ diagnostic stage=AUTHORIZING\n"
    . "2026/12/01 03:45:01 authorize Upstox research feed: private-provider-url?token=secret-123\n"
    . "2026/12/01 03:45:02 SYN+ diagnostic snapshot quality=DEGRADED valid=1 rejected=5\n"
    . "2026/12/01 03:45:03 SYN+ diagnostic bridge=DELIVERED\n");
$synDiagnostics = (new OpsController($config))->synPlusDiagnostics();
expect($synDiagnostics['process'] === 'NOT_OBSERVED', 'missing collector PID must not be reported running');
expect($synDiagnostics['log_readable'] === true, 'collector log should be readable');
expect(array_column($synDiagnostics['events'], 'code') === ['AUTHORIZING', 'AUTHORIZATION_FAILED', 'DEGRADED', 'DELIVERED'], 'collector events must be classified in order');
expect($synDiagnostics['events'][2]['valid'] === 1 && $synDiagnostics['events'][2]['rejected'] === 5, 'snapshot counters must be preserved');
expect(!str_contains(json_encode($synDiagnostics), 'secret-123'), 'collector diagnostics must not expose raw provider errors');

$authPath = $root . '/secrets/ops-auth.json';
$auth = new Auth($authPath);
expect(!$auth->initialized(), 'auth should start uninitialized');
$auth->initialize('0123456789abcdef');
expect($auth->initialized(), 'auth should initialize once');
expect($auth->authorized('0123456789abcdef'), 'auth should accept matching initialized token');
expect(!$auth->authorized('wrong'), 'auth should reject wrong token');
expect(is_file($authPath), 'auth hash should be persisted');
$authPayload = json_decode(file_get_contents($authPath) ?: '{}', true);
expect(
    is_array($authPayload)
    && isset($authPayload['token_hash'])
    && !str_contains((string) $authPayload['token_hash'], '0123456789abcdef'),
    'plaintext admin token must not be persisted'
);

AtomicFile::writeJson($config->configPath(), ['timeframes' => ['1m'], 'nifty' => [], 'synthetic' => []]);
expect(is_file($config->configPath()), 'config should be atomically written');

$stored = AtomicFile::writeSecrets($config->secretsPath(), [
    'UPSTOX_ACCESS_TOKEN' => 'abc123',
]);
expect($stored === ['UPSTOX_ACCESS_TOKEN'], 'secret write should report key only');
$secretFile = file_get_contents($config->secretsPath()) ?: '';
expect(str_contains($secretFile, 'abc123'), 'secret should be persisted for systemd EnvironmentFile use');

$release = (new ReleaseCatalog($config->releasesRoot(), $config->currentLink()))->snapshot();
expect($release['current'] === 'r2', 'current release should resolve from symlink');
expect($release['available'] === ['r2', 'r1'], 'release list should be sorted newest-first');
expect($release['mode'] === 'staged', 'symlink release should report staged mode');

$directRoot = $root . '/direct';
mkdir($directRoot . '/public', 0750, true);
AtomicFile::writeJson($directRoot . '/public/qnext-release.json', [
    'version' => 'abc123def456',
]);
$direct = (new ReleaseCatalog(
    $directRoot . '/releases',
    $directRoot . '/current',
    $directRoot . '/public/qnext-release.json',
))->snapshot();
expect($direct['current'] === 'abc123def456', 'direct deployment should read public manifest version');
expect($direct['available'] === [], 'direct deployment should not invent staged releases');
expect($direct['mode'] === 'direct', 'direct deployment should report direct mode');

$control = new ServiceControl($config->helperPath);
try {
    $control->run('shell');
    expect(false, 'arbitrary helper actions must be rejected');
} catch (RuntimeException) {
}

$flatRoot = $root . '/flat';
mkdir($flatRoot . '/deploy', 0750, true);
mkdir($flatRoot . '/config', 0750, true);
file_put_contents($flatRoot . '/deploy/qnext-ops-user', "#!/bin/bash\n");
chmod($flatRoot . '/deploy/qnext-ops-user', 0640);
AtomicFile::writeJson($flatRoot . '/config/q1-market.example.json', [
    'timeframes' => ['1m'],
    'nifty' => ['instrument_id' => 'NSE:NIFTY50', 'provider_key' => 'NSE_INDEX|Nifty 50'],
    'synthetic' => [
        'instrument_id' => 'QNEXT:NIFTY-SYN',
        'version' => 'nifty-syn-v2',
        'minimum_valid_candidates' => 3,
        'max_leg_age_ms' => 2000,
        'max_leg_time_skew_ms' => 1000,
        'auto' => [
            'strike_interval' => 50,
            'active_strikes' => 5,
            'warm_strikes' => 7,
            'atm_hysteresis_points' => 5,
            'atm_confirmation_ms' => 750,
        ],
    ],
]);
AtomicFile::writeJson($flatRoot . '/config/q1-market.json', []);

$_SERVER['QNEXT_PRIVATE_ROOT'] = $flatRoot;
$_SERVER['QNEXT_PUBLIC_ROOT'] = $flatRoot . '/public';
$flatConfig = OpsConfig::fromEnvironment();
expect(
    $flatConfig->helperPath === $flatRoot . '/deploy/qnext-ops-user',
    'flattened private layout helper should be detected'
);
$flatControl = new ServiceControl(
    $flatConfig->helperPath,
    [],
    $flatRoot . '/run/control-request',
    $flatRoot . '/run/desired-state',
    $flatRoot . '/run/cron-heartbeat',
);
expect(
    $flatControl->helperAvailable(),
    'readable helper should be available even without execute bit'
);
mkdir($flatRoot . '/run', 0750, true);
file_put_contents($flatRoot . '/run/cron-heartbeat', (string) time());
expect(
    $flatControl->controlMode() === 'cron',
    'active cron heartbeat should take precedence over direct process control'
);
$flatController = new OpsController($flatConfig);
$unsupportedGold = $flatController->okxGoldState();
expect(($unsupportedGold['supported'] ?? true) === false, 'old Market Core must not claim OKX support');
expect(($unsupportedGold['running_enabled'] ?? true) === false, 'old Market Core must not show gold live');
try {
    $flatController->setOKXGold(true);
    expect(false, 'admin must not enable gold on an unsupported Market Core release');
} catch (RuntimeException) {
}
expect(!is_file($flatConfig->okxGoldConfigPath()), 'unsupported gold action must not persist any configuration');
$unsupportedSwap = $flatController->okxSwapState();
expect(($unsupportedSwap['supported'] ?? true) === false, 'old Market Core must not advertise USDT swap');
expect(($unsupportedSwap['running_enabled'] ?? true) === false, 'old Market Core must not falsely show swap live');
try {
    $flatController->setOKXSwap(true);
    expect(false, 'unsupported Market Core must reject USDT swap enable');
} catch (RuntimeException) {
}
expect(!is_file($flatConfig->okxSwapConfigPath()), 'unsupported swap operation must not change config');
AtomicFile::writeJson($flatConfig->okxSwapConfigPath(), ['enabled' => true]);
$savedSwap = $flatController->okxSwapState();
expect(($savedSwap['configured'] ?? false) === true && ($savedSwap['supported'] ?? true) === false,
    'swap desired state is persisted but must not imply live availability');

AtomicFile::writeJson($flatConfig->okxGoldConfigPath(), ['enabled' => true]);
$persistedGold = $flatController->okxGoldState();
expect(($persistedGold['configured'] ?? false) === true, 'private gold control should retain desired state');
expect(($persistedGold['supported'] ?? true) === false, 'desired state must not imply deployed feed support');


$labControl = new IntelligenceLabControl($flatConfig);
$labStatus = $labControl->status();
expect(
    ($labStatus['experiments'] ?? null) === []
    && str_ends_with((string) ($labStatus['storage_root'] ?? ''), '/storage/intelligence-lab'),
    'Intelligence Lab status should use isolated storage'
);
expect(
    ($labStatus['ml_runtime']['state'] ?? '') === 'UNKNOWN',
    'Intelligence Lab ML runtime should be explicit before first bootstrap check'
);
AtomicFile::writeJson($flatRoot . '/run/intelligence-lab-python.json', [
    'schema' => 'QNEXT.INTELLIGENCE.LAB.PYTHON/1',
    'state' => 'READY',
    'message' => 'isolated Lab ML runtime is ready',
    'python' => $flatRoot . '/runtime/intelligence-lab-venv/bin/python',
]);
$labStatus = $labControl->status();
expect(
    ($labStatus['ml_runtime']['state'] ?? '') === 'READY',
    'Intelligence Lab status should expose isolated ML runtime state'
);
$labSnapshot = [
    'schema' => 'QNEXT.INTELLIGENCE.LAB.CHART_SNAPSHOT/1',
    'feature_schema_version' => 'qnext-chart-indicators-v1',
    'created_at_ms' => 1800000000000,
    'instrument_id' => 'QNEXT:NIFTY',
    'timeframe' => '1m',
    'indicator_configuration_hash' => str_repeat('a', 64),
    'indicators' => [[
        'instance_id' => 'ema-1',
        'title' => 'Adaptive EMA',
        'kind' => 'script',
        'source_hash' => str_repeat('b', 64),
        'configuration_hash' => str_repeat('c', 64),
        'inputs' => [],
    ]],
    'feature_rows' => [[
        'bar_time_ms' => 1799999940000,
        'features' => ['indicator.ema_1.plot.ema' => 100.0],
    ]],
    'current_features' => ['indicator.ema_1.plot.ema' => 100.0],
];
$labQueued = $labControl->importSnapshot(['snapshot' => $labSnapshot]);
expect(
    ($labQueued['queued'] ?? false) === true
    && is_file($flatRoot . '/run/intelligence-lab-request.json'),
    'Intelligence Lab import should use its own queue'
);
$labRequest = json_decode(file_get_contents($flatRoot . '/run/intelligence-lab-request.json') ?: '{}', true);
expect(
    ($labRequest['schema'] ?? '') === 'QNEXT.INTELLIGENCE.LAB.REQUEST/1'
    && ($labRequest['action'] ?? '') === 'import',
    'Intelligence Lab queue must be schema-bound and action-bound'
);
AtomicFile::writeJson($flatRoot . '/run/intelligence-lab-result.json', ['state' => 'RUNNING', 'request_id' => 'unrelated']);
expect($labControl->status()['operation']['state'] === 'QUEUED', 'Unrelated result must not mask queued request');
AtomicFile::writeJson($flatRoot . '/run/intelligence-lab-result.json', ['state' => 'RUNNING', 'request_id' => $labRequest['request_id'], 'action' => 'import']);
expect($labControl->status()['operation']['state'] === 'RUNNING', 'Matching worker receipt proves actual execution started');
$duplicateRejected = false;
try { $labControl->importSnapshot(['snapshot' => $labSnapshot]); } catch (RuntimeException $error) { $duplicateRejected = true; }
expect($duplicateRejected, 'Running request cannot be overwritten');
unlink($flatRoot . '/run/intelligence-lab-request.json');
expect($labControl->status()['operation']['state'] === 'UNVERIFIED', 'Orphaned worker receipt cannot imply completion');
unlink($flatRoot . '/run/intelligence-lab-result.json');


$shadowStart = $labControl->startShadow([
    'experimentId' => 'lab-shadow-smoke',
    'horizonBars' => 3,
    'minSamples' => 30,
]);
expect(
    ($shadowStart['queued'] ?? false) === true,
    'Shadow-Live start should use the isolated Lab queue'
);
$shadowStartRequest = json_decode(
    file_get_contents($flatRoot . '/run/intelligence-lab-request.json') ?: '{}',
    true
);
expect(
    ($shadowStartRequest['action'] ?? '') === 'start-shadow',
    'Shadow-Live start action should be queue-bound'
);
unlink($flatRoot . '/run/intelligence-lab-request.json');

$shadowCertify = $labControl->certifyShadow([
    'experimentId' => 'lab-shadow-smoke',
]);
expect(
    ($shadowCertify['queued'] ?? false) === true,
    'Shadow certification should use the isolated Lab queue'
);
$shadowCertifyRequest = json_decode(
    file_get_contents($flatRoot . '/run/intelligence-lab-request.json') ?: '{}',
    true
);
expect(
    ($shadowCertifyRequest['action'] ?? '') === 'certify-shadow',
    'Shadow certification action should be queue-bound'
);
unlink($flatRoot . '/run/intelligence-lab-request.json');

$shadowExperimentRoot = $flatRoot . '/storage/intelligence-lab/experiments/lab-shadow-smoke';
mkdir($shadowExperimentRoot . '/shadow', 0750, true);
AtomicFile::writeJson($shadowExperimentRoot . '/manifest.json', [
    'schema' => 'QNEXT.INTELLIGENCE.LAB/1',
    'experiment_id' => 'lab-shadow-smoke',
    'name' => 'Shadow smoke',
    'instrument_id' => 'QNEXT:NIFTY',
    'timeframe' => '1m',
    'indicator_ids' => ['ema-1'],
    'indicator_configuration_hash' => str_repeat('a', 64),
    'feature_schema_version' => 'qnext-chart-indicators-v1',
    'created_at_ms' => 1800000000000,
    'lifecycle_state' => 'SHADOW',
    'source' => 'MANUAL',
    'notes' => '',
]);
AtomicFile::writeJson($shadowExperimentRoot . '/shadow/config.json', [
    'schema' => 'QNEXT.INTELLIGENCE.LAB.SHADOW_CONFIG/1',
    'experiment_id' => 'lab-shadow-smoke',
    'started_at_ms' => 1800000000000,
    'horizon_bars' => 3,
    'min_samples' => 30,
]);
$unusedExperimentRoot = $flatRoot . '/storage/intelligence-lab/experiments/lab-unused-smoke';
mkdir($unusedExperimentRoot, 0750, true);
AtomicFile::writeJson($unusedExperimentRoot . '/manifest.json', [
    'schema' => 'QNEXT.INTELLIGENCE.LAB/1',
    'experiment_id' => 'lab-unused-smoke',
    'lifecycle_state' => 'EXPERIMENT',
]);
$removable = array_column($labControl->status()['experiments'], 'removable', 'experiment_id');
expect($removable['lab-unused-smoke'] === true && $removable['lab-shadow-smoke'] === false,
    'Lab card removal must distinguish unused and protected experiments');
try {
    $labControl->cleanup(['operation' => 'preview', 'experimentId' => '']);
    expect(false, 'missing experiment ID must be rejected before queuing');
} catch (RuntimeException $error) {
    expect(str_contains($error->getMessage(), 'experimentId'), 'invalid cleanup ID must report its field');
}
expect(!is_file($flatRoot . '/run/intelligence-lab-request.json'), 'invalid cleanup must not enqueue work');
$labControl->cleanup(['operation' => 'preview', 'experimentId' => 'lab-unused-smoke']);
$cleanup = json_decode(file_get_contents($flatRoot . '/run/intelligence-lab-request.json') ?: '{}', true);
expect(($cleanup['payload']['experimentId'] ?? '') === 'lab-unused-smoke'
    && ($cleanup['payload']['operation'] ?? '') === 'preview', 'cleanup must target the selected card ID');
unlink($flatRoot . '/run/intelligence-lab-request.json');
try {
    $labControl->removeExperiment(['experimentId' => 'lab-unused-smoke', 'previewToken' => 'bad']);
    expect(false, 'card removal requires explicit confirmation and valid preview');
} catch (RuntimeException $error) {
    expect(str_contains($error->getMessage(), 'confirmation'), 'invalid removal must be refused');
}
$labControl->removeExperiment(['experimentId' => 'lab-unused-smoke', 'previewToken' => str_repeat('a', 64),
    'confirm' => 'REMOVE UNUSED LAB EXPERIMENT']);
$remove = json_decode(file_get_contents($flatRoot . '/run/intelligence-lab-request.json') ?: '{}', true);
expect(($remove['action'] ?? '') === 'remove-experiment' && ($remove['payload']['experimentId'] ?? '') === 'lab-unused-smoke',
    'card removal must use its own narrowly scoped queue action');
unlink($flatRoot . '/run/intelligence-lab-request.json');
$shadowTargets = $labControl->shadowTargets();
expect(
    count($shadowTargets['targets'] ?? []) === 1
    && ($shadowTargets['targets'][0]['experiment_id'] ?? '') === 'lab-shadow-smoke'
    && ($shadowTargets['targets'][0]['started_at_ms'] ?? 0) === 1800000000000,
    'Shadow-Live target discovery should expose only active Shadow experiments'
);

$shadowQueued = $labControl->submitShadowObservation([
    'experimentId' => 'lab-shadow-smoke',
    'indicatorConfigurationHash' => str_repeat('a', 64),
    'featureSchemaVersion' => 'qnext-chart-indicators-v1',
    'barTimeMs' => 1800000060000,
    'createdAtMs' => 1800000120000,
    'featureRows' => [[
        'bar_time_ms' => 1800000060000,
        'features' => ['indicator.ema_1.plot.ema' => 101.0],
    ]],
    'currentFeatures' => ['indicator.ema_1.plot.ema' => 101.0],
]);
expect(
    ($shadowQueued['queued'] ?? false) === true,
    'Shadow-Live observation should enter the append-only inbox'
);
$shadowInbox = glob($flatRoot . '/run/intelligence-lab-shadow-inbox/*.json') ?: [];
expect(
    count($shadowInbox) === 1,
    'Shadow-Live inbox should retain each observation as an independent request'
);

$seeded = $flatController->getConfig();
expect(
    isset($seeded['timeframes']) && $seeded['timeframes'] === ['1m'],
    'empty market config should be replaced with packaged default'
);

$candleState = $flatController->candleTimeframes();
expect(
    ($candleState['enabled'] ?? []) === ['5s', '1m'],
    'candle formation should reflect configured timeframes'
);
$chartState = $flatController->chartTimeframes();
expect(
    ($chartState['enabled'] ?? []) === ['1m']
    && ($chartState['candleEnabled'] ?? []) === ['5s', '1m'],
    'chart display should default to the candle-enabled subset'
);
try {
    $flatController->saveChartTimeframes(['enabled' => ['15s']]);
    expect(false, 'chart display must reject a timeframe whose candle formation is disabled');
} catch (RuntimeException) {
}
$savedCandles = $flatController->saveCandleTimeframes(['enabled' => ['15s', '1m']]);
expect(
    ($savedCandles['enabled'] ?? []) === ['5s', '15s', '1m'],
    'candle formation selection should save independently'
);
$savedChart = $flatController->saveChartTimeframes(['enabled' => ['5s', '15s']]);
expect(
    ($savedChart['enabled'] ?? []) === ['5s', '15s'],
    'chart display selection should save independently'
);
$timeframeConfig = json_decode(file_get_contents($flatConfig->configPath()) ?: '{}', true);
expect(
    ($timeframeConfig['timeframes'] ?? []) === ['5s', '15s', '1m']
    && ($timeframeConfig['chart_timeframes'] ?? []) === ['5s', '15s'],
    'formation and chart display selections should persist separately'
);

$activation = $flatController->marketActivation();
expect(
    ($activation['active'] ?? []) === ['NIFTY', 'BANKNIFTY', 'MIDCPNIFTY', 'FINNIFTY', 'SENSEX', 'BANKEX'],
    'all markets should default active when active_markets is absent'
);
$savedActivation = $flatController->saveActiveMarkets(['active' => ['NIFTY', 'SENSEX']]);
expect(
    ($savedActivation['active'] ?? []) === ['NIFTY', 'SENSEX'],
    'active market selection should be saved'
);
$activeConfig = json_decode(file_get_contents($flatConfig->configPath()) ?: '{}', true);
expect(
    ($activeConfig['active_markets'] ?? []) === ['NIFTY', 'SENSEX'],
    'active market selection should persist in q1-market.json'
);


AtomicFile::writeJson($flatRoot . '/config/qnext-indicators.example.json', [
    'schema' => 'QNEXT.INDICATORS/1',
    'revision' => 1,
    'indicators' => [[
        'id' => 'adaptive-ema-qalg',
        'name' => 'Adaptive EMA [QALG]',
        'category' => 'QNext',
        'kind' => 'adaptive-ema-qalg',
        'enabled' => true,
        'defaults' => [
            'priceSource' => 'close',
            'emaLength' => 20,
            'lookbackPeriod' => 30,
            'stddevMultiplier' => 2.0,
            'atrLength' => 14,
            'atrMultiplier' => 1.5,
            'upColor' => '#00ffaa',
            'downColor' => '#ff0000',
            'colorBars' => true,
        ],
    ]],
]);

$indicatorCatalog = $flatController->customIndicators();
expect(
    count($indicatorCatalog['indicators'] ?? []) === 1
    && ($indicatorCatalog['indicators'][0]['name'] ?? '') === 'Adaptive EMA [QALG]',
    'custom indicator catalog should seed from packaged defaults'
);
$createdIndicator = $flatController->createCustomIndicator([
    'id' => 'adaptive-ema-qalg-2',
    'name' => 'Adaptive EMA Test',
    'kind' => 'adaptive-ema-qalg',
    'enabled' => true,
    'defaults' => [
        'priceSource' => 'close',
        'emaLength' => 10,
        'lookbackPeriod' => 20,
        'stddevMultiplier' => 2.0,
        'atrLength' => 14,
        'atrMultiplier' => 1.5,
        'upColor' => '#00ffaa',
        'downColor' => '#ff0000',
        'colorBars' => true,
    ],
]);
expect(
    ($createdIndicator['saved'] ?? false) === true,
    'custom indicator create should persist'
);
$updatedIndicator = $flatController->updateCustomIndicator('adaptive-ema-qalg-2', ['enabled' => false]);
expect(
    ($updatedIndicator['indicator']['enabled'] ?? true) === false,
    'custom indicator update should persist'
);
$deletedIndicator = $flatController->deleteCustomIndicator('adaptive-ema-qalg-2');
expect(
    ($deletedIndicator['deleted'] ?? false) === true,
    'custom indicator delete should persist'
);

$pineIndicator = $flatController->createCustomIndicator([
    'id' => 'pine-ema-cross',
    'name' => 'Pine EMA Cross',
    'kind' => 'pine-v6',
    'enabled' => true,
    'script' => "//@version=6\nindicator(\"Pine EMA Cross\", overlay=true)\nplot(ta.ema(close, 9))\n",
    'description' => 'Pine v6 smoke test',
]);
expect(
    ($pineIndicator['indicator']['language'] ?? '') === 'pine'
    && str_contains((string) ($pineIndicator['indicator']['script'] ?? ''), '//@version=6'),
    'Pine v6 custom indicator source should persist'
);
try {
    $flatController->createCustomIndicator([
        'id' => 'pine-v5-rejected',
        'name' => 'Old Pine',
        'kind' => 'pine-v6',
        'enabled' => true,
        'script' => "//@version=5\nindicator(\"Old Pine\")\n",
    ]);
    expect(false, 'Pine v5 source must be rejected by the Pine v6 catalog');
} catch (RuntimeException) {
}

$indieSource = "# indie:lang_version = 5\n# source-only test\n";
$indieIndicator = $flatController->createCustomIndicator([
    'id' => 'indie-example',
    'name' => 'Indie example',
    'kind' => 'indie-v5',
    'enabled' => false,
    'script' => $indieSource,
]);
expect(
    ($indieIndicator['indicator']['language'] ?? '') === 'indie'
    && ($indieIndicator['indicator']['enabled'] ?? true) === false
    && ($indieIndicator['indicator']['script'] ?? '') === $indieSource,
    'Indie source must persist disabled and unchanged'
);
$indieUpdated = $flatController->updateCustomIndicator('indie-example', ['script' => $indieSource . "# edited\n"]);
expect(($indieUpdated['indicator']['script'] ?? '') === $indieSource . "# edited\n", 'Indie source edit persists');
$rejected = false;
try {
    $flatController->updateCustomIndicator('indie-example', ['enabled' => true]);
} catch (RuntimeException) { $rejected = true; }
expect($rejected, 'Indie execution must be rejected by the server');
foreach (["//@version=6\n", "# indie:lang_version = 4\n", $indieSource . str_repeat('x', 262144)] as $invalidIndie) {
    $rejected = false;
    try {
        $flatController->updateCustomIndicator('indie-example', ['script' => $invalidIndie]);
    } catch (RuntimeException) { $rejected = true; }
    expect($rejected, 'Invalid Indie source envelope must be rejected');
}
$indieCatalog = $flatController->customIndicators();
$indieItems = array_values(array_filter($indieCatalog['indicators'], static fn ($item) => $item['id'] === 'indie-example'));
expect(count($indieItems) === 1 && $indieItems[0]['enabled'] === false && $indieItems[0]['script'] === $indieSource . "# edited\n", 'Rejected updates leave stored Indie source unchanged');
expect(($flatController->deleteCustomIndicator('indie-example')['deleted'] ?? false) === true, 'Indie source can be deleted');

mkdir($flatRoot . '/logs', 0750, true);
mkdir($flatRoot . '/bin', 0750, true);
file_put_contents($flatRoot . '/bin/qnext-market-core', 'legacy-binary');
file_put_contents($flatRoot . '/bin/qnext-market-core-testv2', 'versioned-binary');
file_put_contents($flatRoot . '/bin/qnext-market-core.current', "qnext-market-core-testv2\n");
expect(
    $flatConfig->marketCoreBinaryCandidates()[0] === $flatRoot . '/bin/qnext-market-core-testv2',
    'diagnostics should prefer the versioned binary selected by qnext-market-core.current'
);
file_put_contents(
    $flatRoot . '/logs/market-core.log',
    "market-core starting\nAuthorization: Bearer secret-token\naccess_token=secret-value\nmarket-core stopped\n"
);
$secretResult = $flatController->saveSecrets([
    'DHAN_CLIENT_ID' => 'test-client',
    'DHAN_ACCESS_TOKEN' => 'test-token',
]);
expect(
    ($secretResult['resilienceConfigured'] ?? false) === true,
    'saving Dhan secrets should create auto-leg-compatible resilience config'
);
$resilienceConfig = json_decode(
    file_get_contents($flatConfig->resilienceConfigPath()) ?: '{}',
    true,
);
expect(
    is_array($resilienceConfig)
    && count($resilienceConfig['instruments'] ?? []) === 1
    && ($resilienceConfig['instruments'][0]['instrument_id'] ?? '') === 'NSE:NIFTY50'
    && ($resilienceConfig['instruments'][0]['dhan_provider_key'] ?? '') === 'IDX_I|13|INDEX',
    'web-managed Dhan resilience config should contain only the canonical NIFTY mapping in auto-leg mode'
);

$diagnostics = $flatController->diagnostics();
expect($diagnostics['binaryFound'] === true, 'diagnostics should find flattened Market Core binary');
expect(count($diagnostics['logLines']) === 4, 'diagnostics should return bounded log lines');
$diagnosticText = implode("\n", $diagnostics['logLines']);
expect(!str_contains($diagnosticText, 'secret-token'), 'diagnostics should redact bearer tokens');
expect(!str_contains($diagnosticText, 'secret-value'), 'diagnostics should redact access tokens');

// Regression: an operator editing an older snapshot must not overwrite newer
// scoped config changes, and successful revision-checked saves preserve them.
$marketForm = $flatController->marketActivation();
$flatController->saveActiveMarkets(['active' => ['NIFTY'], 'expected_version' => $marketForm['version']]);
$rejected = false;
try {
    $flatController->saveActiveMarkets(['active' => ['SENSEX'], 'expected_version' => $marketForm['version']]);
} catch (RuntimeException $error) { $rejected = str_contains($error->getMessage(), 'reload'); }
expect($rejected && $flatController->marketActivation()['active'] === ['NIFTY'], 'stale market form must not overwrite a newer selection');
$flatController->saveActiveMarkets(['active' => ['NIFTY', 'SENSEX']]);
$before = $flatController->configSnapshot();
$flatController->saveActiveMarkets(['active' => ['NIFTY']]);
$after = $flatController->configSnapshot();
expect($before['version'] !== $after['version'], 'scoped save changes config revision');
$rejected = false;
try {
    $flatController->saveConfig(['expected_version' => $before['version'], 'config' => $before['config']]);
} catch (RuntimeException $error) {
    $rejected = str_contains($error->getMessage(), 'reload');
}
expect($rejected && $flatController->configSnapshot() === $after, 'stale editor must preserve newer configuration');
$edited = $after['config'];
$edited['workspace'] = ['chart_engine' => 'vela'];
$flatController->saveConfig(['expected_version' => $after['version'], 'config' => $edited]);
expect($flatController->getConfig()['active_markets'] === ['NIFTY'], 'fresh editor preserves scoped settings');

// A live cron heartbeat is not proof that a command ran. Queue IDs must
// survive page reload, duplicate commands must be rejected, and a stale
// receipt must never be presented as success.
$receiptRoot = $flatRoot . '/runtime-receipt-fixture';
mkdir($receiptRoot, 0750, true);
file_put_contents($receiptRoot . '/heartbeat', (string) time());
file_put_contents($receiptRoot . '/desired-state', "stopped\n");
$tracked = new ServiceControl($flatConfig->helperPath, [], $receiptRoot . '/control-request',
    $receiptRoot . '/desired-state', $receiptRoot . '/heartbeat');
$queued = $tracked->run('start');
expect($queued['operation']['state'] === 'QUEUED' && $tracked->operation() === $queued['operation'], 'runtime receipt must persist');
expect($tracked->desiredState() === 'stopped', 'queue must not claim requested state has been applied');
$rejected = false;
try { $tracked->run('restart'); } catch (RuntimeException) { $rejected = true; }
expect($rejected && trim(file_get_contents($receiptRoot . '/control-request')) === 'start', 'pending command cannot be overwritten');
$oldReceipt = $queued['operation'];
$oldReceipt['checked_at'] = gmdate('c', time()-301);
AtomicFile::writeJson($receiptRoot . '/control-operation.json', $oldReceipt);
expect($tracked->operation()['state'] === 'UNVERIFIED', 'stale receipt is not a verified success');

// Staged release must win over an obsolete root helper.
$staged = $flatRoot . '/staged-release';
mkdir($staged . '/private/deploy', 0750, true);
file_put_contents($staged . '/private/deploy/qnext-ops-user', "#!/bin/bash\n");
symlink($staged, $flatRoot . '/current');
$selected = OpsConfig::fromEnvironment();
expect(realpath($selected->helperPath) === realpath($staged . '/private/deploy/qnext-ops-user'), 'active release helper takes precedence');
unlink($flatRoot . '/current');

// Verify stale indicator edits/deletes do not overwrite a newer revision.
$flatController->createCustomIndicator(['id' => 'indie-example', 'name' => 'Indie revision fixture',
    'kind' => 'indie-v5', 'enabled' => false, 'script' => $indieSource]);
$indicatorBefore = $flatController->customIndicators();
$indicatorChanged = $flatController->updateCustomIndicator('indie-example', ['description' => 'new description', 'expected_revision' => $indicatorBefore['revision']]);
$rejected = false;
try { $flatController->deleteCustomIndicator('indie-example', $indicatorBefore['revision']); }
catch (RuntimeException $error) { $rejected = str_contains($error->getMessage(), 'reload'); }
expect($rejected && $flatController->customIndicators()['revision'] === $indicatorChanged['revision'], 'stale indicator delete must preserve newer revision');

// Direct-mode receipts distinguish a legacy command return from a verified result.
$directRoot = $flatRoot . '/direct-receipt-fixture';
mkdir($directRoot, 0750, true);
$helper = $directRoot . '/fixture-helper';
file_put_contents($helper, "#!/bin/bash\necho active\n");
$direct = new ServiceControl($helper, [], $directRoot . '/request', $directRoot . '/desired', $directRoot . '/heartbeat');
if ($direct->processControlAvailable()) {
    $oldDirect = $direct->run('restart');
    expect($oldDirect['ok'] && $oldDirect['operation']['state'] === 'UNVERIFIED', 'legacy direct helper must not imply verified execution');
    file_put_contents($helper, "#!/bin/bash\necho QNEXT_CONTROL_VERIFIED\n");
    $newDirect = $direct->run('start');
    expect($newDirect['operation']['state'] === 'SUCCEEDED' && $direct->operation() === $newDirect['operation'], 'verified direct helper receipt persists');
    file_put_contents($helper, "#!/bin/bash\nexit 4\n");
    $failedDirect = $direct->run('stop');
    expect(!$failedDirect['ok'] && $direct->operation()['state'] === 'FAILED', 'failed direct operation remains visible');
}

// The watchlist changes only the existing bounded historical polling lane.
$minute = $flatController->minuteWatchlist();
$stock = ['symbol' => 'RELIANCE', 'name' => 'Reliance Industries', 'provider_key' => 'NSE_EQ|INE002A01018'];
$savedMinute = $flatController->saveMinuteWatchlist(['expected_version' => $minute['version'], 'enabled' => true, 'symbols' => [$stock]]);
expect($savedMinute['enabled'] === true && $savedMinute['symbols'] === [$stock], 'NSE minute watchlist persists');
foreach ([
    ['expected_version' => $minute['version'], 'enabled' => false, 'symbols' => []],
    ['expected_version' => $savedMinute['version'], 'enabled' => true, 'symbols' => [$stock, $stock]],
    ['expected_version' => $savedMinute['version'], 'enabled' => true, 'symbols' => [['symbol' => 'SENSEX', 'name' => 'Sensex', 'provider_key' => 'BSE_INDEX|SENSEX']]],
    ['expected_version' => $savedMinute['version'], 'enabled' => true, 'symbols' => [['symbol' => 'BANKNIFTY', 'name' => 'Bank Nifty', 'provider_key' => 'NSE_INDEX|Nifty Bank']]],
] as $badMinute) {
    $rejected = false;
    try { $flatController->saveMinuteWatchlist($badMinute); } catch (RuntimeException $error) { $rejected = true; }
    expect($rejected && $flatController->minuteWatchlist() === $savedMinute, 'invalid minute watchlist must preserve saved config');
}
$bseStock = ['symbol' => 'RELIANCE', 'name' => 'Reliance BSE', 'provider_key' => 'BSE_EQ|INE002A01018'];
$both = $flatController->saveMinuteWatchlist(['expected_version' => $savedMinute['version'], 'enabled' => true, 'symbols' => [$stock, $bseStock]]);
expect($both['symbols'] === [$stock, $bseStock], 'Same ticker on two exchanges has separate history identity');
$disabledBse = $bseStock + ['disabled' => true];
$savedMinute = $flatController->saveMinuteWatchlist(['expected_version' => $both['version'], 'enabled' => true, 'symbols' => [$stock, $disabledBse]]);
expect($savedMinute['symbols'] === [$stock, $disabledBse], 'individual disable preserves symbol');
$rejected = false;
try {
    $flatController->saveMinuteWatchlist(['expected_version' => $savedMinute['version'], 'enabled' => true, 'symbols' => [$stock + ['disabled' => 'true']]]);
} catch (RuntimeException $error) { $rejected = true; }
expect($rejected && $flatController->minuteWatchlist() === $savedMinute, 'non-boolean symbol state rejected');
$offMinute = $flatController->saveMinuteWatchlist(['expected_version' => $savedMinute['version'], 'enabled' => false, 'symbols' => [$stock]]);
expect($offMinute['enabled'] === false && $offMinute['symbols'] === [$stock], 'disable preserves watchlist');
$offlineCatalog = \QNext\Ops\DirectFeedConfig::catalog(null);
expect($offlineCatalog['discovery_status'] === 'unavailable', 'provider outage must be visible');
expect(count($offlineCatalog['instruments']) === 2 && $offlineCatalog['instruments'][0]['candidate'] === true, 'staging candidates remain labelled during outage');
$onlineCatalog = \QNext\Ops\DirectFeedConfig::catalog([
    'adapter' => 'okx-linear-swap', 'discovered_at' => 'fixture',
    'instruments' => [
        ['instrument_id' => 'OKX:BTC-USDT-SWAP', 'provider_key' => 'BTC-USDT-SWAP'],
        ['instrument_id' => 'OKX:BTC-USDT-SWAP', 'provider_key' => 'BTC-USDT-SWAP'],
        ['instrument_id' => 'OKX:XAU-USDT-SWAP', 'provider_key' => 'XAU-USDT-SWAP'],
        ['instrument_id' => 'BITUNIX:UNKNOWN', 'provider_key' => 'ETH-USDT-SWAP'],
    ],
]);
expect($onlineCatalog['discovery_status'] === 'available' && count($onlineCatalog['instruments']) === 3, 'catalog validates and deduplicates discovered contracts');
expect($onlineCatalog['instruments'][0]['adapter'] === 'okx-linear-swap' && !$onlineCatalog['instruments'][0]['candidate'], 'discovered contract has explicit adapter evidence');
echo "QNext Ops API smoke: PASS\n";
