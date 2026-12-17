<?php

declare(strict_types=1);

header('Content-Type: application/json; charset=utf-8');
header('Cache-Control: no-store');
header('X-Content-Type-Options: nosniff');
// Retired Strategy Lab endpoint: old browser clients receive no markers and no upstream request is made.
echo json_encode(['available' => false, 'enabled' => false, 'instrumentId' => 'QNEXT:NIFTY-SYN+', 'timeframe' => '1m', 'sessionId' => '', 'markers' => []], JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR);
