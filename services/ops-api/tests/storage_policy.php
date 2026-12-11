<?php
declare(strict_types=1);
require_once dirname(__DIR__) . '/src/AtomicFile.php';
require_once dirname(__DIR__) . '/src/StoragePolicy.php';
use QNext\Ops\StoragePolicy;

function storagePolicyAssert(bool $value): void {
    if (!$value) throw new RuntimeException('storage policy assertion failed');
}
function rejected(callable $call): void {
    try { $call(); } catch (RuntimeException $e) { return; }
    throw new RuntimeException('invalid policy was accepted');
}
$root = sys_get_temp_dir() . '/qnext-policy-' . bin2hex(random_bytes(8));
mkdir($root);
mkdir($root . '/config');
try {
    $policy = new StoragePolicy($root);
    storagePolicyAssert($policy->read()['raw_days'] === null);
    storagePolicyAssert($policy->read()['raw_capture'] === 'inherit');
    storagePolicyAssert($policy->read()['archive_enabled'] === false);
    $job = ['raw_capture' => 'off', 'option_sampling' => 'off', 'chart_cleanup' => 'verify', 'chart_cleanup_run' => '1800000000000', 'confirm' => 'APPLY STORAGE POLICY'];
    $policy->save($job, false);
    storagePolicyAssert($policy->read()['chart_cleanup'] === 'verify');
    rejected(fn() => $policy->save(array_replace($job, ['chart_cleanup' => 'local']), false));
    rejected(fn() => $policy->save(array_replace($job, ['chart_cleanup' => 'local']), true));
    rejected(fn() => $policy->save(['raw_capture' => true, 'confirm' => 'APPLY STORAGE POLICY'], false));
    $policy->save(['raw_capture' => 'off', 'option_sampling' => 'off', 'confirm' => 'APPLY STORAGE POLICY'], false);
    storagePolicyAssert($policy->read()['raw_capture'] === 'off');
    storagePolicyAssert($policy->status()['research_backup_ready'] === false);
    rejected(fn() => $policy->save(['raw_days' => 7, 'confirm' => 'APPLY STORAGE POLICY'], false));
    rejected(fn() => $policy->save(['archive_enabled' => true], true));
    rejected(fn() => $policy->save(['research_auto_retire' => true, 'confirm' => 'APPLY STORAGE POLICY'], false));
    rejected(fn() => $policy->save(['quant_quarantine_days' => 30, 'confirm' => 'APPLY STORAGE POLICY'], false));
    rejected(fn() => $policy->save(['lab_quarantine_days' => 7, 'confirm' => 'APPLY STORAGE POLICY'], true));
    rejected(fn() => $policy->save(['warning_percent' => 95, 'critical_percent' => 90, 'confirm' => 'APPLY STORAGE POLICY'], true));
    $policy->save(['archive_enabled' => true, 'option_sampling' => '15s', 'confirm' => 'APPLY STORAGE POLICY'], false);
    storagePolicyAssert($policy->read()['archive_enabled'] === true);
    storagePolicyAssert($policy->read()['option_sampling'] === '15s');
    $policy->save(['option_sampling' => 'off', 'confirm' => 'APPLY STORAGE POLICY'], false);
    storagePolicyAssert($policy->read()['option_sampling'] === 'off');
    $policy->save(['raw_days' => 15, 'log_rotation_enabled' => true, 'confirm' => 'APPLY STORAGE POLICY'], true);
    storagePolicyAssert($policy->read()['raw_days'] === 15);
    storagePolicyAssert($policy->status()['state'] === 'NOT_RUN');
} finally {
    @unlink($root . '/config/storage-policy.json');
    @rmdir($root . '/config');
    @rmdir($root);
}
echo "storage policy PASS\n";
