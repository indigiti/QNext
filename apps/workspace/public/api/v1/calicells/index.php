<?php
declare(strict_types=1);
require dirname(__DIR__) . '/_market_core_proxy.php';

if (strtoupper($_SERVER['REQUEST_METHOD'] ?? 'GET') !== 'GET') {
    qnext_proxy_fail(405, 'method not allowed');
}
$empty = ['schema' => 'QNEXT.CALICELLS.RESEARCH/1', 'readings' => []];
$root = rtrim(qnext_proxy_value('QNEXT_PRIVATE_ROOT'), '/');
if ($root === '') {
    $root = dirname(dirname(dirname(__DIR__, 3))) . '/private_html/qnext';
}
$id = $_GET['instrument_id'] ?? '';
$tf = $_GET['timeframe'] ?? '';
if (!is_string($id) || !preg_match('/^[A-Za-z0-9:_+.\-]{1,128}$/D', $id)
    || !is_string($tf) || !in_array($tf, ['5s','15s','30s','1m','2m','3m','5m'], true)) {
    qnext_proxy_fail(400, 'invalid CaliCells request');
}
function qnext_cali_json(string $path, int $limit): array {
    if (is_link($path) || !is_file($path) || !is_readable($path)) {
        return [];
    }
    $raw = @file_get_contents($path, false, null, 0, $limit + 1);
    if (!is_string($raw) || strlen($raw) > $limit) {
        return [];
    }
    $value = json_decode($raw, true);
    return is_array($value) ? $value : [];
}
$config = qnext_cali_json($root . '/config/qnext-calicells.json', 16384);
if (($config['schema'] ?? '') !== $empty['schema'] || ($config['publish_research'] ?? false) !== true) {
    echo json_encode($empty); exit;
}
$allowed = false;
$horizon = null;
$targets = $config['targets'] ?? [];
if (is_array($targets) && count($targets) <= 4) {
    foreach ($targets as $target) {
        if (is_array($target) && ($target['instrument_id'] ?? '') === $id && ($target['timeframe'] ?? '') === $tf) {
            $allowed = true;
            $horizon = $target['horizon_bars'] ?? null;
            break;
        }
    }
}
if (!$allowed || !is_int($horizon) || $horizon < 1 || $horizon > 12) {
    echo json_encode($empty); exit;
}
$file = $root . '/storage/intelligence/calicells-public/' . hash('sha256', $id . '|' . $tf) . '.json';
$snapshot = qnext_cali_json($file, 262144);
if (($snapshot['schema'] ?? '') !== $empty['schema'] || ($snapshot['instrumentId'] ?? '') !== $id
    || ($snapshot['timeframe'] ?? '') !== $tf || ($snapshot['horizonBars'] ?? null) !== $horizon
    || !is_array($snapshot['readings'] ?? null)) {
    echo json_encode($empty); exit;
}
// Publish only the dedicated research snapshot; never model manifests, private
// strategy records, account data, or arbitrary files. Browser revalidates every row.
echo json_encode(['schema' => $empty['schema'], 'readings' => array_slice($snapshot['readings'], -400)], JSON_UNESCAPED_SLASHES);
