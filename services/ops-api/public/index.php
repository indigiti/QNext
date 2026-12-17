<?php

declare(strict_types=1);

use QNext\Ops\Auth;
use QNext\Ops\IntelligenceControl;
use QNext\Ops\IntelligenceLabControl;
use QNext\Ops\OpsConfig;
use QNext\Ops\OpsController;
use QNext\Ops\PaperProxy;
use QNext\Ops\LoginThrottle;
use QNext\Ops\StorageHealth;
use QNext\Ops\StorageDays;
use QNext\Ops\StoragePolicy;
use QNext\Ops\SessionPolicy;

require_once dirname(__DIR__) . '/bootstrap.php';
require_once dirname(__DIR__) . '/src/IntelligenceControl.php';
require_once dirname(__DIR__) . '/src/IntelligenceLabControl.php';
require_once dirname(__DIR__) . '/src/LoginThrottle.php';
require_once dirname(__DIR__) . '/src/SessionPolicy.php';
require_once dirname(__DIR__) . '/src/StoragePolicy.php';
require_once dirname(__DIR__) . '/src/DirectFeedConfig.php';
require_once dirname(__DIR__) . '/src/AdminAudit.php';

const QNEXT_OPS_SESSION_COOKIE = 'qnext_ops_session';

header('Content-Type: application/json; charset=utf-8');
header('Cache-Control: no-store');
header('X-Content-Type-Options: nosniff');
header('Referrer-Policy: no-referrer');
header("Content-Security-Policy: default-src 'none'; frame-ancestors 'none'");

function respond(int $status, array $payload): never
{
    if (isset($GLOBALS['qnextAudit'])) {
        [$audit, $method, $operation] = $GLOBALS['qnextAudit'];
        if (!$audit->record($method, $operation, $status)) {
            $payload['audit_recorded'] = false;
            error_log('QNext admin audit write failed');
        }
    }
    http_response_code($status);
    echo json_encode($payload, JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR);
    exit;
}

function request_body(): array
{
    // Bound request memory before parsing, including chunked requests.
    // Large indicator imports still have a generous 2 MiB envelope.
    $limit = (request_path() === '/intelligence-lab/import' ? 9 : 2) * 1024 * 1024;
    $length = $_SERVER['CONTENT_LENGTH'] ?? '';
    if (is_string($length) && ctype_digit($length) && (float) $length > $limit) {
        respond(413, ['error' => 'request body too large']);
    }
    $raw = file_get_contents('php://input', false, null, 0, $limit + 1);
    if ($raw === false) throw new RuntimeException('cannot read request body');
    if (strlen($raw) > $limit) respond(413, ['error' => 'request body too large']);
    if (trim($raw) === '') return [];
    $decoded = json_decode($raw, true, 64, JSON_THROW_ON_ERROR);
    if (!is_array($decoded) || !str_starts_with(ltrim($raw), '{')) {
        throw new RuntimeException('request body must be a JSON object');
    }
    return $decoded;
}

function request_path(): string
{
    $route = $_GET['route'] ?? null;
    if (is_string($route) && str_starts_with($route, '/')) {
        return $route;
    }

    $path = parse_url($_SERVER['REQUEST_URI'] ?? '/', PHP_URL_PATH) ?: '/';
    $prefix = '/qnext/admin/api';
    if (str_starts_with($path, $prefix)) {
        $path = substr($path, strlen($prefix)) ?: '/';
    }
    if (str_starts_with($path, '/index.php')) {
        $path = substr($path, strlen('/index.php')) ?: '/';
    }
    return $path;
}

function request_is_https(): bool
{
    $https = strtolower(trim((string) ($_SERVER['HTTPS'] ?? '')));
    if ($https !== '' && $https !== 'off' && $https !== '0') {
        return true;
    }
    return strtolower(trim((string) ($_SERVER['HTTP_X_FORWARDED_PROTO'] ?? ''))) === 'https';
}

function set_admin_session_cookie(string $session, int $ttl): void
{
    setcookie(QNEXT_OPS_SESSION_COOKIE, $session, [
        'expires' => time() + $ttl,
        'path' => '/qnext/admin/',
        'secure' => request_is_https(),
        'httponly' => true,
        'samesite' => 'Strict',
    ]);
}

function clear_admin_session_cookie(): void
{
    setcookie(QNEXT_OPS_SESSION_COOKIE, '', [
        'expires' => 1,
        'path' => '/qnext/admin/',
        'secure' => request_is_https(),
        'httponly' => true,
        'samesite' => 'Strict',
    ]);
}

function provided_admin_token(): ?string
{
    $custom = $_SERVER['HTTP_X_QNEXT_OPS_TOKEN'] ?? null;
    if (is_string($custom) && trim($custom) !== '') {
        return trim($custom);
    }

    $authorization = $_SERVER['HTTP_AUTHORIZATION']
        ?? $_SERVER['REDIRECT_HTTP_AUTHORIZATION']
        ?? null;
    if (is_string($authorization)
        && preg_match('/^Bearer\s+(.+)$/i', trim($authorization), $matches) === 1) {
        return trim($matches[1]);
    }
    return null;
}

function require_admin_browser_request(): void
{
    // Browser cookie mutations need a non-simple header; token clients remain supported.
    if (($_SERVER['HTTP_X_QNEXT_ADMIN_REQUEST'] ?? '') !== '1') {
        respond(403, ['error' => 'forbidden']);
    }
}

try {
    $config = OpsConfig::fromEnvironment();
    $auth = new Auth($config->authPath(), $config->adminToken);
    $method = strtoupper($_SERVER['REQUEST_METHOD'] ?? 'GET');
    $path = request_path();
    $remote = (string) ($_SERVER['REMOTE_ADDR'] ?? 'unknown');
    $limiter = new LoginThrottle($config->privateRoot . '/run/ops-auth-limits');

    if ($method === 'GET' && $path === '/setup-status') {
        respond(200, [
            'initialized' => $auth->initialized(),
            'recovery_configured' => $auth->recoveryConfigured(),
        ]);
    }

    if ($method === 'POST' && $path === '/setup') {
        if ($auth->initialized()) {
            respond(409, ['error' => 'admin token is already initialized']);
        }
        $body = request_body();
        $token = $body['token'] ?? null;
        if (!is_string($token)) {
            respond(400, ['error' => 'token is required']);
        }
        $retry = $limiter->consume('session', $remote);
        if ($retry > 0) {
            header('Retry-After: ' . $retry);
            respond(429, ['error' => 'too many setup attempts']);
        }
        // Provision this token out of band, not through an unauthenticated visitor.
        $expectedSetupToken = getenv('QNEXT_OPS_BOOTSTRAP_TOKEN');
        if (!is_string($expectedSetupToken) || trim($expectedSetupToken) === '') {
            $expectedSetupToken = $_SERVER['QNEXT_OPS_BOOTSTRAP_TOKEN'] ?? $_ENV['QNEXT_OPS_BOOTSTRAP_TOKEN'] ?? '';
        }
        if (!is_string($expectedSetupToken) || strlen(trim($expectedSetupToken)) < 16) {
            respond(503, ['error' => 'administrator bootstrap is not configured']);
        }
        if (!hash_equals(trim($expectedSetupToken), trim($token))) {
            respond(403, ['error' => 'invalid bootstrap token']);
        }
        $auth->initialize($token);
        $session = $auth->issueSessionForToken($token);
        if ($session === null) {
            clear_admin_session_cookie();
            respond(409, ['error' => 'credential changed; sign in again']);
        }
        set_admin_session_cookie($session, Auth::sessionTTLSeconds());
        respond(201, ['initialized' => true, 'authenticated' => true]);
    }

    if ($method === 'GET' && $path === '/session') {
        $session = $_COOKIE[QNEXT_OPS_SESSION_COOKIE] ?? null;
        $authenticated = $auth->authorizedSession(is_string($session) ? $session : null);
        respond(200, [
            'authenticated' => $authenticated,
            'expires_in_seconds' => $authenticated ? Auth::sessionTTLSeconds() : 0,
        ]);
    }

    if ($method === 'POST' && $path === '/session') {
        $retry = $limiter->consume('session', $remote);
        if ($retry > 0) {
            header('Retry-After: ' . $retry);
            respond(429, ['error' => 'too many sign-in attempts']);
        }
        $body = request_body();
        $token = $body['token'] ?? null;
        $session = is_string($token) ? $auth->issueSessionForToken($token) : null;
        if ($session === null) {
            clear_admin_session_cookie();
            respond(403, ['error' => 'forbidden']);
        }
        $limiter->reset('session', $remote);
        set_admin_session_cookie($session, Auth::sessionTTLSeconds());
        respond(200, [
            'authenticated' => true,
            'expires_in_seconds' => Auth::sessionTTLSeconds(),
        ]);
    }

    if ($method === 'POST' && $path === '/auth/recover') {
        $retry = $limiter->consume('recover', $remote);
        if ($retry > 0) {
            header('Retry-After: ' . $retry);
            respond(429, ['error' => 'too many recovery attempts']);
        }
        $body = request_body();
        $recoveryCode = $body['recovery_code'] ?? null;
        $newToken = $body['new_token'] ?? null;
        if (!is_string($recoveryCode) || !is_string($newToken)) {
            respond(400, ['error' => 'recovery_code and new_token are required']);
        }
        if (!$auth->recoverWithCode($recoveryCode, $newToken)) {
            usleep(350000);
            clear_admin_session_cookie();
            respond(403, ['error' => 'forbidden']);
        }
        $limiter->reset('recover', $remote);
        $session = $auth->issueSessionForToken($newToken);
        if ($session === null) {
            clear_admin_session_cookie();
            respond(409, ['error' => 'credential changed; sign in again']);
        }
        set_admin_session_cookie($session, Auth::sessionTTLSeconds());
        respond(200, [
            'authenticated' => true,
            'recovery_consumed' => true,
            'expires_in_seconds' => Auth::sessionTTLSeconds(),
        ]);
    }

    if ($method === 'DELETE' && $path === '/session') {
        $activeCookie = $_COOKIE[QNEXT_OPS_SESSION_COOKIE] ?? null;
        if (is_string($activeCookie) && $auth->authorizedSession($activeCookie)) {
            require_admin_browser_request();
        }
        clear_admin_session_cookie();
        respond(200, ['authenticated' => false]);
    }

    $provided = provided_admin_token();
    $session = $_COOKIE[QNEXT_OPS_SESSION_COOKIE] ?? null;
    $headerAuthorized = $auth->authorized($provided);
    $sessionAuthorized = $auth->authorizedSession(is_string($session) ? $session : null);
    if (!$headerAuthorized && !$sessionAuthorized) {
        respond(403, ['error' => 'forbidden']);
    }
    if ($sessionAuthorized && !$headerAuthorized && !in_array($method, ['GET', 'HEAD'], true)) {
        require_admin_browser_request();
    }

    $audit = new \QNext\Ops\AdminAudit($config->privateRoot . '/run/admin-audit.jsonl');
    if ($method === 'GET' && $path === '/audit-log') {
        respond(200, ['events' => $audit->events()]);
    }
    if (in_array($method, ['POST', 'PUT', 'DELETE'], true)) {
        // Only the static first route segment; never tokens, bodies, IDs or URLs.
        $operation = explode('/', ltrim($path, '/'), 2)[0];
        if (!in_array($operation, ['auth','config','active-markets','candle-timeframes','chart-timeframes','session-policy','direct-feeds','okx-xauusd','okx-xauusdt','service','releases','rollback','secrets','storage-policy','storage-days','history-repair','custom-indicators','workspace-settings','intelligence','intelligence-lab','syn-plus-paper','smoke','dhan-standby-check','access'], true)) $operation = 'other';
        $GLOBALS['qnextAudit'] = [$audit, $method, $operation];
    }

    // These routes are administrator-only onboarding management. No
    // ordinary-user identity or broker account is trusted by this API.
    if (str_starts_with($path, '/access/')) {
        $store = new \QNext\Ops\InviteApprovalStore($config->privateRoot . '/secrets/access-governance.json');
        $governance = new \QNext\Ops\AccessGovernance($store);
        $features = new \QNext\Ops\FeatureEntitlements($store);
        $actor = 'ops-admin';
        if ($method === 'GET' && $path === '/access/overview') {
            respond(200, $governance->adminSnapshot());
        }
        if ($method === 'GET' && preg_match('#^/access/effective/([A-Za-z0-9._:@+-]{1,128})$#D', $path, $matches)) {
            respond(200, $features->effectiveForUser($matches[1]));
        }
        if ($method === 'POST') {
            $input = request_body();
            if ($path === '/access/policy') respond(200, $governance->updatePolicy($input));
            if ($path === '/access/invites') respond(201, $governance->issueInvite($input,$actor));
            if ($path === '/access/redeem') respond(201, $governance->redeemInvite($input));
            if ($path === '/access/decision') {
                if (!is_string($input['registration_id'] ?? null) || !is_string($input['decision'] ?? null)) throw new RuntimeException('registration and decision required');
                respond(200, $governance->recordDecision($input['registration_id'],$actor,'ADMIN',$input['decision']));
            }
            if ($path === '/access/account') {
                if (!is_string($input['registration_id'] ?? null) || !is_bool($input['active'] ?? null)) throw new RuntimeException('registration and account status required');
                respond(200, $governance->setAccountGate($input['registration_id'],$input['active'],$actor));
            }
            if ($path === '/access/entitlements') {
                if (!is_string($input['user_id'] ?? null) || !is_array($input['entitlements'] ?? null)) throw new RuntimeException('user and entitlements required');
                respond(200, $features->setForUser($input['user_id'],$input['entitlements'],$actor));
            }
        }
        respond(404, ['error' => 'unknown access governance route']);
    }

    if ($method === 'POST' && $path === '/auth/recovery-code') {
        $recovery = $auth->generateRecoveryCode();
        respond(201, [
            'recovery_code' => $recovery['code'],
            'generated_at' => $recovery['generated_at'],
        ]);
    }

    if ($method === 'DELETE' && $path === '/auth/recovery-code') {
        $auth->revokeRecoveryCode();
        respond(200, ['recovery_configured' => false]);
    }

    $controller = new OpsController($config);
    $paper = new PaperProxy($config->paperRuntimeUrl);
    $intelligence = new IntelligenceControl($config);
    $intelligenceLab = new IntelligenceLabControl($config);

    // Destructive history movements are disabled unless the PHP host is explicitly opted in.
    $storageActionsEnabled = in_array(
        strtolower(trim((string) (getenv('QNEXT_STORAGE_ACTIONS_ENABLED') ?: ($_SERVER['QNEXT_STORAGE_ACTIONS_ENABLED'] ?? '')))),
        ['1', 'true', 'yes'],
        true,
    );
    // Explicit, authenticated one-day deletion is separately available by
    // default; legacy archive/quarantine gates remain unchanged. Hosts can
    // explicitly disable this manual action without disabling inventory.
    $manualSetting = getenv('QNEXT_MANUAL_STORAGE_REMOVE_ENABLED');
    if ($manualSetting === false) $manualSetting = $_SERVER['QNEXT_MANUAL_STORAGE_REMOVE_ENABLED'] ?? '1';
    $manualActionsEnabled = in_array(strtolower(trim((string) $manualSetting)), ['1', 'true', 'yes'], true);
    $storagePolicy = new StoragePolicy($config->privateRoot);
    if ($method === 'GET' && $path === '/storage-policy') {
        respond(200, $storagePolicy->snapshot() + ['maintenance' => $storagePolicy->status(), 'actions_enabled' => $storageActionsEnabled]);
    }
    if ($method === 'POST' && $path === '/storage-policy') {
        $saved = $storagePolicy->save(request_body(), $storageActionsEnabled, $manualActionsEnabled);
        respond(200, ['policy' => $saved, 'version' => StoragePolicy::version($saved), 'maintenance' => $storagePolicy->status(), 'actions_enabled' => $storageActionsEnabled, 'activation' => 'runtime_settings_on_restart']);
    }
    $storageDays = new StorageDays($config->privateRoot, $storageActionsEnabled, $manualActionsEnabled);
    if ($method === 'GET' && $path === '/storage-operation') {
        respond(200, $storageDays->operationStatus());
    }
    if ($method === 'GET' && $path === '/storage-days') {
        respond(200, $storageDays->inventory());
    }
    if ($method === 'GET' && preg_match('#^/storage-days/([A-Za-z0-9_.+-]{1,80})$#D', $path, $matches)) {
        respond(200, $storageDays->inventory($matches[1]));
    }
    if ($method === 'POST' && $path === '/storage-days/keep') {
        $body = request_body();
        $symbol = $body['symbol'] ?? null;
        $date = $body['date'] ?? null;
        $keep = $body['keep'] ?? null;
        if (!is_string($symbol) || !is_string($date) || !is_bool($keep)) {
            respond(400, ['error' => 'symbol, date and boolean keep are required']);
        }
        respond(200, $storageDays->keep($symbol, $date, $keep));
    }
    if ($method === 'POST' && $path === '/storage-days/recycle') {
        $confirm = request_body()['confirm'] ?? null;
        if (!in_array($confirm, ['PERMANENTLY REMOVE EXPIRED HISTORY', 'PERMANENTLY REMOVE EXPIRED HISTORY AND JOURNALS'], true)) {
            respond(400, ['error' => 'Explicit permanent cleanup confirmation required']);
        }
        respond(202, $storageDays->queueRecycle($confirm === 'PERMANENTLY REMOVE EXPIRED HISTORY AND JOURNALS'));
    }
    if ($method === 'POST' && $path === '/storage-days/remove') {
        $body = request_body();
        $scope = $body['scope'] ?? 'candles';
        $symbol = $scope === 'candles' ? ($body['symbol'] ?? null) : $scope;
        $date = $body['date'] ?? null;
        if (!in_array($scope, ['candles', 'raw', 'options'], true) || !is_string($symbol) || !is_string($date) || ($body['confirm'] ?? null) !== 'PERMANENTLY REMOVE') {
            respond(400, ['error' => 'symbol, date and permanent deletion confirmation required']);
        }
        if (!$manualActionsEnabled) {
            respond(409, ['error' => 'Manual removal is explicitly disabled by the host.']);
        }
        $core = $controller->status();
        $diagnostics = $controller->diagnostics();
        $stopped = ($core['service']['state'] ?? null) === 'stopped'
            && ($core['marketCore']['health']['ok'] ?? true) === false
            && ($diagnostics['pidAlive'] ?? true) === false
            && ($diagnostics['desiredState'] ?? null) === 'stopped';
        respond(202, $storageDays->queueManualRemove($symbol, $date, $stopped, $scope));
    }
    if ($method === 'POST' && in_array($path, ['/storage-days/quarantine', '/storage-days/restore'], true)) {
        $body = request_body();
        $symbol = $body['symbol'] ?? null;
        $date = $body['date'] ?? null;
        $confirm = $body['confirm'] ?? null;
        if (!is_string($symbol) || !is_string($date) || $confirm !== 'I UNDERSTAND') {
            respond(400, ['error' => 'symbol, date and explicit confirmation are required']);
        }
        if (!$storageActionsEnabled) {
            respond(409, ['error' => 'Storage Remove/Restore is disabled. Complete staging rollback verification before enabling it.']);
        }
        $core = $controller->status();
        $diagnostics = $controller->diagnostics();
        $stopped = ($core['service']['state'] ?? null) === 'stopped'
            && ($core['marketCore']['health']['ok'] ?? true) === false
            && ($diagnostics['pidAlive'] ?? true) === false;
        respond(200, $path === '/storage-days/quarantine'
            ? $storageDays->quarantine($symbol, $date, $stopped)
            : $storageDays->restore($symbol, $date, $stopped));
    }
    if ($method === 'GET' && $path === '/storage-health') {
        respond(200, StorageHealth::snapshot($config->privateRoot . '/storage') + [
            'full_inventory' => StorageHealth::cachedInventory($config->privateRoot),
        ]);
    }
    if ($method === 'GET' && $path === '/status') {
        respond(200, $controller->status());
    }
    if ($path === '/session-policy' && in_array($method, ['GET', 'POST'], true)) {
        $policy = new SessionPolicy(dirname($config->configPath()) . '/session-policy.json');
        if ($method === 'GET') {
            respond(200, ['policy' => $policy->read(), 'activation' => 'future_reload_pending']);
        }
        respond(200, $policy->append(request_body()));
    }
    if ($method === 'GET' && $path === '/config-snapshot') {
        respond(200, $controller->configSnapshot());
    }
    if ($method === 'GET' && $path === '/config') {
        respond(200, $controller->getConfig());
    }
    if ($method === 'GET' && $path === '/diagnostics') {
        respond(200, $controller->diagnostics());
    }
    if ($method === 'GET' && $path === '/feed-status') {
        respond(200, $controller->feedStatus());
    }
    if ($method === 'GET' && $path === '/okx-xauusd') {
        respond(200, $controller->okxGoldState());
    }
    if ($method === 'PUT' && $path === '/okx-xauusd') {
        $body = request_body();
        if (!array_key_exists('enabled', $body) || !is_bool($body['enabled'])) {
            respond(400, ['error' => 'enabled must be a JSON boolean']);
        }
        if (array_key_exists('record_1s', $body) && !is_bool($body['record_1s'])) {
            respond(400, ['error' => 'record_1s must be a JSON boolean']);
        }
        if (array_key_exists('expected_version', $body) && (!is_string($body['expected_version']) || !preg_match('/^[a-f0-9]{64}$/D', $body['expected_version']))) {
            respond(400, ['error' => 'invalid expected_version']);
        }
        respond(200, $controller->setOKXGold($body['enabled'], $body['record_1s'] ?? null, $body['expected_version'] ?? null));
    }
    if ($method === 'GET' && $path === '/okx-xauusdt') {
        respond(200, $controller->okxSwapState());
    }
    if ($method === 'PUT' && $path === '/okx-xauusdt') {
        $body = request_body();
        if (!array_key_exists('enabled', $body) || !is_bool($body['enabled'])) {
            respond(400, ['error' => 'enabled must be a JSON boolean']);
        }
        if (array_key_exists('record_1s', $body) && !is_bool($body['record_1s'])) {
            respond(400, ['error' => 'record_1s must be a JSON boolean']);
        }
        if (array_key_exists('expected_version', $body) && (!is_string($body['expected_version']) || !preg_match('/^[a-f0-9]{64}$/D', $body['expected_version']))) {
            respond(400, ['error' => 'invalid expected_version']);
        }
        respond(200, $controller->setOKXSwap($body['enabled'], $body['record_1s'] ?? null, $body['expected_version'] ?? null));
    }
    // Routes below this point inherit the existing admin token/session gate.
    // POST performs one rate-limited, read-only backend telemetry snapshot.
    if ($method === 'GET' && $path === '/performance-report') {
        respond(200, $controller->latestPerformanceReport());
    }
    if ($method === 'POST' && $path === '/performance-report') {
        respond(200, $controller->capturePerformanceReport());
    }
    if ($method === 'POST' && in_array($path, ['/intelligence/cleanup', '/intelligence-lab/cleanup'], true)) {
        $body = request_body();
        $operation = $body['operation'] ?? null;
        if (!in_array($operation, ['preview', 'quarantine', 'restore', 'purge'], true)) {
            respond(400, ['error' => 'invalid cleanup operation']);
        }
        if ($operation !== 'preview' && !$storageActionsEnabled) {
            respond(403, ['error' => 'storage actions are locked until staging verification']);
        }
        respond(200, $path === '/intelligence/cleanup' ? $intelligence->cleanup($body) : $intelligenceLab->cleanup($body));
    }
    if ($method === 'GET' && $path === '/intelligence') {
        respond(200, $intelligence->status());
    }
    if ($method === 'POST' && $path === '/intelligence/train') {
        respond(200, $intelligence->train(request_body()));
    }
    if ($method === 'POST' && $path === '/intelligence/promote') {
        respond(200, $intelligence->promote(request_body()));
    }
    if ($method === 'POST' && $path === '/intelligence/rollback') {
        respond(200, $intelligence->rollback(request_body()));
    }
    if ($method === 'GET' && preg_match('#^/intelligence-lab/advisory/([A-Za-z0-9_-]{1,96})$#D', $path, $matches)) {
        respond(200, $intelligenceLab->certifiedAdvisory($matches[1]));
    }
    if ($method === 'GET' && $path === '/intelligence-lab') {
        respond(200, $intelligenceLab->status() + ['storage_actions_enabled' => $storageActionsEnabled]);
    }
    // Reversible removal of one unused Lab experiment is independent of the
    // global destructive storage gate. The serialized worker revalidates it.
    if ($method === 'POST' && $path === '/intelligence-lab/remove') {
        respond(200, $intelligenceLab->removeExperiment(request_body()));
    }
    if ($method === 'POST' && $path === '/intelligence-lab/import') {
        respond(200, $intelligenceLab->importSnapshot(request_body()));
    }
    if ($method === 'POST' && $path === '/intelligence-lab/backtest') {
        respond(200, $intelligenceLab->backtest(request_body()));
    }
    if ($method === 'POST' && $path === '/intelligence-lab/shadow/start') {
        respond(200, $intelligenceLab->startShadow(request_body()));
    }
    if ($method === 'POST' && $path === '/intelligence-lab/shadow/certify') {
        respond(200, $intelligenceLab->certifyShadow(request_body()));
    }
    if ($method === 'GET' && $path === '/intelligence-lab/shadow-targets') {
        respond(200, $intelligenceLab->shadowTargets());
    }
    if ($method === 'POST' && $path === '/intelligence-lab/shadow-observation') {
        respond(200, $intelligenceLab->submitShadowObservation(request_body()));
    }
    if ($method === 'GET' && $path === '/syn-plus-diagnostics') {
        respond(200, $controller->synPlusDiagnostics());
    }
    if ($method === 'GET' && $path === '/syn-plus-paper') {
        respond(200, $paper->status());
    }
    if ($method === 'POST' && $path === '/syn-plus-paper') {
        respond(200, $paper->control(request_body()));
    }
    if ($method === 'GET' && preg_match('#^/instrument-search/(NSE|BSE)/([0-9]{1,5})/(.+)$#D', $path, $matches)) {
        respond(200, $controller->instrumentSearch($matches[1], rawurldecode($matches[3]), (int) $matches[2]));
    }
    if ($method === 'GET' && $path === '/direct-feed-catalog') {
        respond(200, $controller->directFeedCatalog());
    }
    if ($method === 'GET' && $path === '/direct-feeds') {
        respond(200, $controller->directFeedConfig());
    }
    if ($method === 'PUT' && $path === '/direct-feeds') {
        respond(200, $controller->saveDirectFeedConfig(request_body()));
    }
    if ($method === 'GET' && $path === '/minute-watchlist') {
        respond(200, $controller->minuteWatchlist());
    }
    if ($method === 'PUT' && $path === '/minute-watchlist') {
        respond(200, $controller->saveMinuteWatchlist(request_body()));
    }
    if ($method === 'GET' && $path === '/active-markets') {
        respond(200, $controller->marketActivation());
    }
    if ($method === 'GET' && $path === '/candle-timeframes') {
        respond(200, $controller->candleTimeframes());
    }
    if ($method === 'GET' && $path === '/chart-timeframes') {
        respond(200, $controller->chartTimeframes());
    }
    if ($method === 'GET' && $path === '/history-repair') {
        respond(200, $controller->historicalRepairStatus());
    }
    if ($method === 'GET' && $path === '/custom-indicators') {
        respond(200, $controller->customIndicators());
    }
    if ($method === 'POST' && $path === '/custom-indicators') {
        respond(201, $controller->createCustomIndicator(request_body()));
    }
    if ($method === 'PUT' && preg_match('#^/custom-indicators/([a-z0-9][a-z0-9-]{0,63})$#', $path, $matches)) {
        respond(200, $controller->updateCustomIndicator($matches[1], request_body()));
    }
    if ($method === 'DELETE' && preg_match('#^/custom-indicators/([a-z0-9][a-z0-9-]{0,63})$#', $path, $matches)) {
        $body = request_body();
        $revision = $body['expected_revision'] ?? null;
        if ($revision !== null && !is_int($revision)) respond(400, ['error' => 'Invalid indicator revision']);
        respond(200, $controller->deleteCustomIndicator($matches[1], $revision));
    }
    if ($method === 'POST' && $path === '/history-repair') {
        respond(200, $controller->runHistoricalRepair(request_body()));
    }
    if ($method === 'POST' && $path === '/dhan-standby-check') {
        respond(200, $controller->verifyDhanStandby());
    }
    if ($method === 'PUT' && $path === '/config') {
        respond(200, $controller->saveConfig(request_body()));
    }
    if ($method === 'PUT' && $path === '/active-markets') {
        respond(200, $controller->saveActiveMarkets(request_body()));
    }
    if ($method === 'PUT' && $path === '/candle-timeframes') {
        respond(200, $controller->saveCandleTimeframes(request_body()));
    }
    if ($method === 'PUT' && $path === '/chart-timeframes') {
        respond(200, $controller->saveChartTimeframes(request_body()));
    }
    if ($method === 'POST' && $path === '/secrets') {
        respond(200, $controller->saveSecrets(request_body()));
    }
    if ($method === 'POST' && preg_match('#^/service/(start|stop|restart)$#', $path, $matches)) {
        respond(200, $controller->serviceAction($matches[1]));
    }
    if ($method === 'POST' && $path === '/smoke') {
        respond(200, $controller->smoke());
    }
    if ($method === 'POST' && preg_match('#^/releases/([A-Za-z0-9._-]{1,80})/activate$#', $path, $matches)) {
        respond(200, $controller->activate($matches[1]));
    }
    if ($method === 'POST' && $path === '/rollback') {
        respond(200, $controller->rollback());
    }

    respond(404, ['error' => 'not found']);
} catch (JsonException $error) {
    respond(400, ['error' => 'invalid JSON']);
} catch (RuntimeException $error) {
    respond(400, ['error' => $error->getMessage()]);
} catch (Throwable $error) {
    error_log('QNext Ops API error: ' . $error->getMessage());
    respond(500, ['error' => 'internal error']);
}
