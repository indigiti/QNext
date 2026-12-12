<?php

declare(strict_types=1);

namespace QNext\Ops;

use RuntimeException;

final class ServiceControl
{
    private const ACTIONS = ['status', 'start', 'stop', 'restart', 'smoke', 'rollback', 'activate'];

    public function __construct(
        private readonly string $helperPath,
        private readonly array $environment = [],
        private readonly string $controlRequestPath = '',
        private readonly string $desiredStatePath = '',
        private readonly string $cronHeartbeatPath = '',
    ) {
    }

    public function helperAvailable(): bool
    {
        return is_file($this->helperPath) && is_readable($this->helperPath);
    }

    public function processControlAvailable(): bool
    {
        return function_exists('proc_open')
            && function_exists('proc_close')
            && $this->helperAvailable();
    }

    public function cronControlAvailable(): bool
    {
        if (!$this->helperAvailable() || $this->cronHeartbeatPath === '' || !is_file($this->cronHeartbeatPath)) {
            return false;
        }

        $modified = filemtime($this->cronHeartbeatPath);
        return is_int($modified) && (time() - $modified) <= 150;
    }

    public function controlMode(): string
    {
        if ($this->cronControlAvailable()) {
            return 'cron';
        }
        if ($this->processControlAvailable()) {
            return 'direct';
        }
        return 'setup';
    }

    public function cronCommand(): string
    {
        if (!$this->helperAvailable()) {
            return '';
        }

        return '* * * * * /bin/bash ' . escapeshellarg($this->helperPath) . ' reconcile >/dev/null 2>&1';
    }

    public function desiredState(): string
    {
        if ($this->desiredStatePath === '' || !is_file($this->desiredStatePath)) {
            return 'stopped';
        }

        $value = trim((string) file_get_contents($this->desiredStatePath));
        return $value === 'running' ? 'running' : 'stopped';
    }

    public function run(string $action, ?string $argument = null): array
    {
        $this->validateAction($action, $argument);

        if ($this->cronControlAvailable() && in_array($action, ['start', 'stop', 'restart'], true)) {
            return AtomicFile::withLock($this->controlRequestPath, function () use ($action): array {
                $previous = $this->operation();
                if (is_file($this->controlRequestPath) || in_array($previous['state'] ?? '', ['QUEUED', 'RUNNING'], true)) {
                    throw new RuntimeException('A runtime operation is pending; inspect its result before submitting another');
                }
                $operation = ['request_id' => bin2hex(random_bytes(16)), 'action' => $action,
                    'state' => 'QUEUED', 'requested_at' => gmdate('c'), 'checked_at' => gmdate('c')];
                AtomicFile::writeJson($this->operationPath(), $operation);
                try {
                    // Retain the legacy command file format for existing cron installations.
                    // The supervisor, not the HTTP handler, sets desired state on execution.
                    $this->atomicWrite($this->controlRequestPath, $action . PHP_EOL, 0640);
                } catch (RuntimeException $error) {
                    $operation['state'] = 'FAILED';
                    AtomicFile::writeJson($this->operationPath(), $operation);
                    throw $error;
                }
                return ['ok' => true, 'action' => $action, 'exitCode' => 0,
                    'output' => 'queued for Cloudways cron supervisor', 'error' => '', 'operation' => $operation];
            });
        }

        if ($this->processControlAvailable()) {
            if ($this->controlRequestPath !== '' && in_array($action, ['start', 'stop', 'restart'], true)) {
                return $this->runTrackedDirect($action);
            }
            return $this->runDirect($action, $argument);
        }

        if (in_array($action, ['start', 'stop', 'restart'], true)) {
            throw new RuntimeException(
                'Cloudways cron supervisor is not active; add the cron entry shown in QNext Operations'
            );
        }

        if ($action === 'status') {
            return [
                'ok' => true,
                'action' => 'status',
                'exitCode' => 0,
                'output' => $this->desiredState(),
                'error' => '',
            ];
        }

        throw new RuntimeException('QNext direct process control is unavailable for this action');
    }

    private function runTrackedDirect(string $action): array
    {
        $operation = AtomicFile::withLock($this->controlRequestPath, function () use ($action): array {
            $previous = $this->operation();
            if (is_file($this->controlRequestPath) || in_array($previous['state'] ?? '', ['QUEUED', 'RUNNING'], true)) {
                throw new RuntimeException('A runtime operation is pending; inspect its result before submitting another');
            }
            $receipt = ['request_id' => bin2hex(random_bytes(16)), 'action' => $action, 'state' => 'RUNNING',
                'requested_at' => gmdate('c'), 'checked_at' => gmdate('c')];
            AtomicFile::writeJson($this->operationPath(), $receipt);
            return $receipt;
        });
        try {
            $result = $this->runDirect($action, null);
        } catch (RuntimeException $error) {
            $result = ['ok' => false, 'action' => $action, 'exitCode' => -1, 'output' => '', 'error' => $error->getMessage()];
        }
        $operation['state'] = !$result['ok'] ? 'FAILED'
            : (in_array('QNEXT_CONTROL_VERIFIED', explode("\n", $result['output']), true) ? 'SUCCEEDED' : 'UNVERIFIED');
        $operation['checked_at'] = gmdate('c');
        AtomicFile::withLock($this->controlRequestPath, function () use ($operation): array {
            if (($this->operation()['request_id'] ?? '') === $operation['request_id']) {
                AtomicFile::writeJson($this->operationPath(), $operation);
            }
            return $operation;
        });
        return $result + ['operation' => $operation];
    }

    private function operationPath(): string
    {
        return dirname($this->controlRequestPath) . '/control-operation.json';
    }

    public function operation(): ?array
    {
        if ($this->controlRequestPath === '') return null;
        $path = $this->operationPath();
        if (!is_file($path) || is_link($path)) return null;
        $raw = @file_get_contents($path, false, null, 0, 4097);
        $data = is_string($raw) && strlen($raw) <= 4096 ? json_decode($raw, true) : null;
        if (!is_array($data) || !is_string($data['request_id'] ?? null)
            || !preg_match('/^[a-f0-9]{32}$/D', $data['request_id'])
            || !in_array($data['action'] ?? '', ['start', 'stop', 'restart'], true)
            || !in_array($data['state'] ?? '', ['QUEUED', 'RUNNING', 'SUCCEEDED', 'FAILED', 'UNVERIFIED'], true)
            || !is_string($data['checked_at'] ?? null) || strtotime($data['checked_at']) === false) {
            return null;
        }
        if (in_array($data['state'], ['QUEUED', 'RUNNING'], true)
            && time() - strtotime($data['checked_at']) > 300) {
            $data['state'] = 'UNVERIFIED';
        }
        return $data;
    }

    private function validateAction(string $action, ?string $argument): void
    {
        if (!in_array($action, self::ACTIONS, true)) {
            throw new RuntimeException('unsupported service action');
        }
        if ($action === 'activate') {
            if ($argument === null || !preg_match('/^[A-Za-z0-9._-]{1,80}$/', $argument)) {
                throw new RuntimeException('invalid release version');
            }
        } elseif ($argument !== null) {
            throw new RuntimeException('unexpected service action argument');
        }
    }

    private function runDirect(string $action, ?string $argument): array
    {
        $command = ['/bin/bash', $this->helperPath, $action];
        if ($argument !== null) {
            $command[] = $argument;
        }

        $pipes = [];
        $environment = null;
        if ($this->environment !== []) {
            $environment = array_merge([
                'PATH' => getenv('PATH') ?: '/usr/local/bin:/usr/bin:/bin',
                'HOME' => getenv('HOME') ?: '/',
            ], $this->environment);
        }

        $process = proc_open(
            $command,
            [
                0 => ['file', '/dev/null', 'r'],
                1 => ['pipe', 'w'],
                2 => ['pipe', 'w'],
            ],
            $pipes,
            null,
            $environment,
            ['bypass_shell' => true],
        );

        if (!is_resource($process)) {
            throw new RuntimeException('cannot start QNext service helper');
        }

        $stdout = stream_get_contents($pipes[1]) ?: '';
        $stderr = stream_get_contents($pipes[2]) ?: '';
        fclose($pipes[1]);
        fclose($pipes[2]);
        $exitCode = proc_close($process);

        return [
            'ok' => $exitCode === 0,
            'action' => $action,
            'exitCode' => $exitCode,
            'output' => trim($stdout),
            'error' => trim($stderr),
        ];
    }

    private function atomicWrite(string $path, string $contents, int $mode): void
    {
        if ($path === '') {
            throw new RuntimeException('QNext control state path is not configured');
        }

        $directory = dirname($path);
        if (!is_dir($directory) && !mkdir($directory, 0750, true) && !is_dir($directory)) {
            throw new RuntimeException('cannot create QNext runtime state directory');
        }

        $temporary = tempnam($directory, '.qnext-control-');
        if ($temporary === false) {
            throw new RuntimeException('cannot allocate QNext control state');
        }

        try {
            if (file_put_contents($temporary, $contents, LOCK_EX) === false) {
                throw new RuntimeException('cannot write QNext control state');
            }
            @chmod($temporary, $mode);
            if (!rename($temporary, $path)) {
                throw new RuntimeException('cannot publish QNext control state');
            }
        } finally {
            if (is_file($temporary)) {
                @unlink($temporary);
            }
        }
    }
}
