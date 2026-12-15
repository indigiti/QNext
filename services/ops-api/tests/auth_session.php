<?php

declare(strict_types=1);

use QNext\Ops\Auth;

require_once dirname(__DIR__) . '/bootstrap.php';

function expect_session(bool $condition, string $message): void
{
    if (!$condition) {
        fwrite(STDERR, $message . PHP_EOL);
        exit(1);
    }
}

if (($argv[1] ?? '') === '--recovery-race') {
    $worker = new Auth($argv[2]);
    // Start both attempts together; fixtures contain no production secrets.
    fgets(STDIN);
    echo $worker->recoverWithCode($argv[3], $argv[4]) ? "won\n" : "lost\n";
    exit(0);
}

$root = sys_get_temp_dir() . '/qnext-auth-session-' . bin2hex(random_bytes(4));
mkdir($root, 0750, true);
$authPath = $root . '/ops-auth.json';
$token = '0123456789abcdef-session';
$auth = new Auth($authPath);
$auth->initialize($token);
expect_session($auth->authorized($token), 'persisted token should authorize');

$issuedAt = 1_800_000_000;
$session = $auth->issueSession($issuedAt);
expect_session($auth->authorizedSession($session, $issuedAt + 1), 'fresh session should authorize');
expect_session(
    !$auth->authorizedSession($session, $issuedAt + Auth::sessionTTLSeconds()),
    'expired session must be rejected',
);

$tampered = substr($session, 0, -1) . (str_ends_with($session, '0') ? '1' : '0');
expect_session(!$auth->authorizedSession($tampered, $issuedAt + 1), 'tampered session must be rejected');

$firstRecovery = $auth->generateRecoveryCode();
expect_session($auth->recoveryConfigured(), 'recovery code should be configured after generation');
expect_session(strlen($firstRecovery['code']) >= 40, 'recovery code must have high entropy');
expect_session(
    !$auth->recoverWithCode('wrong-recovery-code', 'new-admin-token-0123456789'),
    'wrong recovery code must be rejected',
);
expect_session($auth->authorized($token), 'wrong recovery attempt must not change the current token');

$secondRecovery = $auth->generateRecoveryCode();
expect_session(
    !$auth->recoverWithCode($firstRecovery['code'], 'new-admin-token-0123456789'),
    'generating a new recovery code must invalidate the previous one',
);

$newToken = 'new-admin-token-0123456789';
expect_session(
    $auth->recoverWithCode($secondRecovery['code'], $newToken),
    'current recovery code should replace the admin token',
);
expect_session(!$auth->authorized($token), 'old persisted token must be rejected after recovery');
expect_session($auth->authorized($newToken), 'new token must authorize after recovery');
expect_session(!$auth->recoveryConfigured(), 'recovery code must be consumed after use');
expect_session(
    !$auth->recoverWithCode($secondRecovery['code'], 'another-admin-token-0123456789'),
    'consumed recovery code must not be reusable',
);
expect_session(
    !$auth->authorizedSession($session, $issuedAt + 1),
    'token recovery must invalidate sessions signed with the previous token hash',
);

$thirdRecovery = $auth->generateRecoveryCode();
expect_session($auth->recoveryConfigured(), 'new admin should be able to provision another recovery code');
$auth->revokeRecoveryCode();
expect_session(!$auth->recoveryConfigured(), 'authenticated revocation must remove the recovery code');
expect_session(
    !$auth->recoverWithCode($thirdRecovery['code'], 'revoked-admin-token-0123456789'),
    'revoked recovery code must be rejected',
);

$legacyPath = $root . '/legacy-recovery.json';
$legacy = new Auth($legacyPath, 'legacy-token-0123456789');
$legacySession = $legacy->issueSession($issuedAt);
expect_session(
    $legacy->authorizedSession($legacySession, $issuedAt + 60),
    'legacy environment credential should support migration sessions',
);
$legacyRecovery = $legacy->generateRecoveryCode();
$recoveredLegacyToken = 'persisted-after-legacy-recovery';
expect_session(
    $legacy->recoverWithCode($legacyRecovery['code'], $recoveredLegacyToken),
    'recovery should migrate a legacy-only admin to a persisted token',
);
expect_session(
    !$legacy->authorized('legacy-token-0123456789'),
    'legacy token must be disabled after recovery',
);
expect_session($legacy->authorized($recoveredLegacyToken), 'recovered persisted token should authorize');

$other = new Auth($root . '/other-missing.json', 'different-legacy-token');
expect_session(
    !$other->authorizedSession($legacySession, $issuedAt + 60),
    'session must be bound to current private auth material',
);

// Concurrent callers must not both consume a single recovery credential.
$raceCode = $auth->generateRecoveryCode()['code'];
$workers = [];
foreach (['race-token-first-0123456789', 'race-token-second-0123456789'] as $candidate) {
    $process = proc_open([PHP_BINARY, __FILE__, '--recovery-race', $authPath, $raceCode, $candidate],
        [0 => ['pipe', 'r'], 1 => ['pipe', 'w'], 2 => ['pipe', 'w']], $pipes);
    expect_session(is_resource($process), 'could not start recovery race fixture');
    $workers[] = [$process, $pipes, $candidate];
}
foreach ($workers as [$process, $pipes]) {
    fwrite($pipes[0], "start\n");
    fclose($pipes[0]);
}
$winners = [];
foreach ($workers as [$process, $pipes, $candidate]) {
    $result = trim(stream_get_contents($pipes[1]));
    $errors = stream_get_contents($pipes[2]);
    fclose($pipes[1]);
    fclose($pipes[2]);
    expect_session(proc_close($process) === 0 && $errors === '', 'recovery worker failed: ' . $errors);
    expect_session(in_array($result, ['won', 'lost'], true), 'unexpected worker result');
    if ($result === 'won') {
        $winners[] = $candidate;
    }
}
expect_session(count($winners) === 1, 'one-time recovery code must have exactly one winner');
expect_session($auth->authorized($winners[0]), 'winning credential must remain active');
expect_session(!$auth->recoveryConfigured(), 'racing recovery must consume the code');

$boundPath = $root . '/bound-session.json';
$bound = new Auth($boundPath);
$bound->initialize('bound-old-token-0123456789');
$oldSession = $bound->issueSessionForToken('bound-old-token-0123456789', $issuedAt);
expect_session(is_string($oldSession) && $bound->authorizedSession($oldSession, $issuedAt + 1), 'valid token must issue bound session');
$bound->replaceToken('bound-new-token-0123456789');
expect_session($bound->issueSessionForToken('bound-old-token-0123456789', $issuedAt) === null, 'rotated token must not sign with new credential');
expect_session(!$bound->authorizedSession($oldSession, $issuedAt + 1), 'old bound session must expire at rotation');
$newSession = $bound->issueSessionForToken('bound-new-token-0123456789', $issuedAt);
expect_session(is_string($newSession) && $bound->authorizedSession($newSession, $issuedAt + 1), 'new token must issue current session');
expect_session($bound->issueSessionForToken('wrong-token-0123456789', $issuedAt) === null, 'wrong token must not issue session');

// New long tokens must compare all bytes, not just bcrypt's first 72.
$long = new Auth($root . '/long.json');
$prefix = str_repeat('a', 72);
$long->initialize($prefix . '-correct');
expect_session($long->authorized($prefix . '-correct'), 'long credential should authorize');
expect_session(!$long->authorized($prefix . '-wrong'), 'truncated credential alias accepted');
expect_session(!$long->authorized(str_repeat('a', 513)), 'oversized credential accepted');

$oldPath = $root . '/old-format.json';
file_put_contents($oldPath, json_encode(['schema'=>'QNEXT.AUTH/2', 'token_hash'=>password_hash($token, PASSWORD_DEFAULT), 'legacy_disabled'=>true]));
expect_session((new Auth($oldPath))->authorized($token), 'existing bcrypt credential compatibility broken');
file_put_contents($oldPath, '{broken');
$broken = new Auth($oldPath, $token);
expect_session($broken->initialized() && !$broken->authorized($token), 'damaged credential reopened legacy or setup access');
expect_session(!$broken->authorizedSession($session, $issuedAt+1), 'damaged auth accepted session');

echo "QNext Ops auth session + recovery: PASS\n";
