<?php

declare(strict_types=1);

namespace QNext\Ops;

use JsonException;
use RuntimeException;

final class Auth
{
    private const SESSION_VERSION = 'v1';
    private const SESSION_TTL_SECONDS = 28800;
    private const MAX_SESSION_TTL_SECONDS = 43200;

    public function __construct(
        private readonly string $authPath,
        private readonly string $legacyExpectedToken = '',
    ) {
    }

    public function initialized(): bool
    {
        return file_exists($this->authPath) || is_link($this->authPath) || $this->persistedHash() !== ''
            || $this->recoveryConfigured()
            || ($this->legacyExpectedToken !== '' && !$this->legacyDisabled());
    }

    public function initialize(string $token): void
    {
        AtomicFile::withLock($this->authPath, function () use ($token): array {
            if ($this->initialized()) {
                throw new RuntimeException('admin token is already initialized');
            }
            $this->writeToken($token, false, 'initial_setup');
            return [];
        });
    }

    public function replaceToken(string $token, string $reason = 'token_rotation'): void
    {
        AtomicFile::withLock($this->authPath, function () use ($token, $reason): array {
            $this->writeToken($token, true, $reason);
            return [];
        });
    }

    public function authorized(?string $providedToken): bool
    {
        if ($providedToken === null || $providedToken === '' || strlen($providedToken) > 512 || preg_match('/[\x00-\x1f\x7f]/', $providedToken)) {
            return false;
        }

        if ($this->authorizedByPersistedHash($providedToken)) {
            return true;
        }

        if ($this->legacyDisabled()) {
            return false;
        }

        return $this->legacyExpectedToken !== ''
            && hash_equals($this->legacyExpectedToken, $providedToken);
    }

    // Authenticate and sign under the credential mutation lock. An old
    // credential must never authorize a session signed with a rotated key.
    public function issueSessionForToken(string $token, ?int $now = null): ?string
    {
        $result = AtomicFile::withLock($this->authPath, function () use ($token, $now): array {
            return ['session' => $this->authorized(trim($token)) ? $this->issueSession($now) : null];
        });
        return $result['session'];
    }

    public function issueSession(?int $now = null): string
    {
        $material = $this->sessionMaterial();
        if ($material === '') {
            throw new RuntimeException('admin authentication is not initialized');
        }

        $issuedAt = $now ?? time();
        $expiresAt = $issuedAt + self::SESSION_TTL_SECONDS;
        $nonce = bin2hex(random_bytes(16));
        $payload = self::SESSION_VERSION . '.' . $expiresAt . '.' . $nonce;
        $signature = hash_hmac('sha256', $payload, $material);
        return $payload . '.' . $signature;
    }

    public function authorizedSession(?string $session, ?int $now = null): bool
    {
        if ($session === null || $session === '' || strlen($session) > 160) {
            return false;
        }

        $parts = explode('.', $session);
        if (count($parts) !== 4) {
            return false;
        }
        [$version, $expiresRaw, $nonce, $signature] = $parts;
        if ($version !== self::SESSION_VERSION
            || !ctype_digit($expiresRaw)
            || !preg_match('/^[a-f0-9]{32}$/', $nonce)
            || !preg_match('/^[a-f0-9]{64}$/', $signature)) {
            return false;
        }

        $current = $now ?? time();
        $expiresAt = (int) $expiresRaw;
        if ($expiresAt <= $current || $expiresAt > $current + self::MAX_SESSION_TTL_SECONDS) {
            return false;
        }

        $material = $this->sessionMaterial();
        if ($material === '') {
            return false;
        }
        $payload = $version . '.' . $expiresRaw . '.' . $nonce;
        $expected = hash_hmac('sha256', $payload, $material);
        return hash_equals($expected, $signature);
    }

    public function generateRecoveryCode(): array
    {
        return AtomicFile::withLock($this->authPath, fn (): array => $this->generateRecoveryCodeLocked());
    }

    private function generateRecoveryCodeLocked(): array
    {
        if (!$this->initialized()) {
            throw new RuntimeException('admin authentication is not initialized');
        }

        $code = rtrim(strtr(base64_encode(random_bytes(32)), '+/', '-_'), '=');
        $generatedAt = gmdate(DATE_ATOM);
        $payload = $this->persistedPayload() ?? [];
        $payload['schema'] = 'QNEXT.AUTH/2';
        $payload['initialized'] = true;
        $payload['recovery_sha256'] = hash('sha256', $code);
        $payload['recovery_generated_at'] = $generatedAt;
        $payload['updated_at'] = $generatedAt;
        if (!array_key_exists('legacy_disabled', $payload)) {
            $payload['legacy_disabled'] = false;
        }
        AtomicFile::writeJson($this->authPath, $payload, 0600);

        return [
            'code' => $code,
            'generated_at' => $generatedAt,
        ];
    }

    public function recoveryConfigured(): bool
    {
        $payload = $this->persistedPayload();
        $hash = is_array($payload) ? ($payload['recovery_sha256'] ?? null) : null;
        return is_string($hash) && preg_match('/^[a-f0-9]{64}$/', $hash) === 1;
    }

    public function recoverWithCode(string $recoveryCode, string $newToken): bool
    {
        $recoveryCode = trim($recoveryCode);
        if ($recoveryCode === '' || strlen($recoveryCode) > 256) {
            return false;
        }

        // Validate and consume the one-time code under the same mutation lock.
        $result = AtomicFile::withLock($this->authPath, function () use ($recoveryCode, $newToken): array {
            return ['recovered' => $this->recoverWithCodeLocked($recoveryCode, $newToken)];
        });
        return $result['recovered'];
    }

    private function recoverWithCodeLocked(string $recoveryCode, string $newToken): bool
    {
        $payload = $this->persistedPayload();
        $expected = is_array($payload) ? ($payload['recovery_sha256'] ?? null) : null;
        if (!is_string($expected) || preg_match('/^[a-f0-9]{64}$/', $expected) !== 1) {
            return false;
        }
        if (!hash_equals($expected, hash('sha256', $recoveryCode))) {
            return false;
        }

        $this->writeToken($newToken, true, 'web_recovery');
        return true;
    }

    public function revokeRecoveryCode(): void
    {
        AtomicFile::withLock($this->authPath, function (): array {
            $this->revokeRecoveryCodeLocked();
            return [];
        });
    }

    private function revokeRecoveryCodeLocked(): void
    {
        $payload = $this->persistedPayload();
        if (!is_array($payload)) {
            return;
        }
        unset($payload['recovery_sha256'], $payload['recovery_generated_at']);
        $payload['updated_at'] = gmdate(DATE_ATOM);
        AtomicFile::writeJson($this->authPath, $payload, 0600);
    }

    public static function sessionTTLSeconds(): int
    {
        return self::SESSION_TTL_SECONDS;
    }

    private function writeToken(string $token, bool $disableLegacy, string $reason): void
    {
        $token = trim($token);
        if (strlen($token) < 16) {
            throw new RuntimeException('admin token must be at least 16 characters');
        }
        if (strlen($token) > 512) {
            throw new RuntimeException('admin token is too long');
        }
        if (str_contains($token, "\n") || str_contains($token, "\r") || str_contains($token, "\0")) {
            throw new RuntimeException('admin token contains invalid control characters');
        }

        // Bcrypt truncates inputs at 72 bytes. Hash a fixed-length,
        // domain-separated representation for all newly written credentials.
        $hash = password_hash(self::tokenHashInput($token), PASSWORD_DEFAULT);
        if (!is_string($hash) || $hash === '') {
            throw new RuntimeException('failed to hash admin token');
        }

        $existing = $this->persistedPayload();
        $createdAt = is_array($existing) && is_string($existing['created_at'] ?? null)
            ? $existing['created_at']
            : gmdate(DATE_ATOM);

        AtomicFile::writeJson($this->authPath, [
            'schema' => 'QNEXT.AUTH/2',
            'initialized' => true,
            'token_hash' => $hash,
            'token_hash_input' => 'sha256-v1',
            'legacy_disabled' => $disableLegacy,
            'reason' => $reason,
            'created_at' => $createdAt,
            'updated_at' => gmdate(DATE_ATOM),
        ], 0600);
    }

    private function authorizedByPersistedHash(string $providedToken): bool
    {
        $payload = $this->persistedPayload();
        $hash = $payload['token_hash'] ?? '';
        $format = $payload['token_hash_input'] ?? 'legacy';
        if (!is_string($hash) || $hash === '' || !in_array($format, ['legacy', 'sha256-v1'], true)) return false;
        return password_verify($format === 'sha256-v1' ? self::tokenHashInput($providedToken) : $providedToken, $hash);
    }

    private static function tokenHashInput(string $token): string
    {
        return hash('sha256', "QNEXT.ADMIN.TOKEN/1\\0" . $token);
    }

    private function sessionMaterial(): string
    {
        $hash = $this->persistedHash();
        if ($hash !== '') {
            return 'persisted:' . $hash;
        }
        if ($this->legacyExpectedToken !== '' && !$this->legacyDisabled()) {
            return 'legacy:' . hash('sha256', $this->legacyExpectedToken);
        }
        return '';
    }

    private function legacyDisabled(): bool
    {
        $payload = $this->persistedPayload();
        // A damaged or unsafe persisted credential must not reactivate an
        // old environment token. Genuine legacy-only installs remain usable.
        return ($payload === null && (file_exists($this->authPath) || is_link($this->authPath)))
            || (is_array($payload) && ($payload['legacy_disabled'] ?? false) === true);
    }

    private function persistedHash(): string
    {
        $payload = $this->persistedPayload();
        $hash = is_array($payload) ? ($payload['token_hash'] ?? null) : null;
        return is_string($hash) ? $hash : '';
    }

    private function persistedPayload(): ?array
    {
        if (is_link($this->authPath) || is_link(dirname($this->authPath)) || !is_file($this->authPath)) {
            return null;
        }

        $raw = file_get_contents($this->authPath, false, null, 0, 16385);
        if ($raw === false || strlen($raw) > 16384 || trim($raw) === '') {
            return null;
        }

        try {
            $payload = json_decode($raw, true, 32, JSON_THROW_ON_ERROR);
        } catch (JsonException) {
            return null;
        }

        return is_array($payload) && in_array($payload['schema'] ?? '', ['QNEXT.AUTH/1', 'QNEXT.AUTH/2'], true) ? $payload : null;
    }
}
