<?php
declare(strict_types=1);
namespace QNext\Ops;

final class AdminAudit
{
    public function __construct(private readonly string $path) {}
    private function open(bool $write)
    {
        if (is_link(dirname($this->path)) || is_link($this->path) || (file_exists($this->path) && !is_file($this->path))) return false;
        $f = @fopen($this->path, $write ? 'c+' : 'r');
        if (!$f) return false;
        $s = fstat($f);
        if (!$s || ($s['mode'] & 0170000) !== 0100000 || $s['nlink'] !== 1 || !flock($f, $write ? LOCK_EX : LOCK_SH)) {
            fclose($f); return false;
        }
        return $f;
    }
    public function record(string $method, string $operation, int $status): bool
    {
        $f = $this->open(true);
        if (!$f) return false;
        try {
            $line = json_encode(['at'=>gmdate('c'),'method'=>$method,'operation'=>$operation,'http_status'=>$status], JSON_THROW_ON_ERROR) . "\n";
            if (fstat($f)['size'] + strlen($line) > 131072 && !ftruncate($f, 0)) return false;
            fseek($f, 0, SEEK_END);
            return fwrite($f, $line) === strlen($line) && fflush($f);
        } finally { fclose($f); }
    }
    public function events(): array
    {
        if (!file_exists($this->path) && !is_link($this->path)) return [];
        $f = $this->open(false);
        if (!$f) throw new \RuntimeException('Audit evidence unavailable');
        try {
            if (fstat($f)['size'] > 131072) throw new \RuntimeException('Audit evidence exceeds bound');
            $rows = [];
            while (($line = fgets($f, 1024)) !== false) {
                $item = json_decode($line, true);
                if (is_array($item) && isset($item['at'],$item['method'],$item['operation'],$item['http_status'])) $rows[] = $item;
            }
            return array_reverse(array_slice($rows, -200));
        } finally { fclose($f); }
    }
}
